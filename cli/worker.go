package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The worker launcher starts agents of the orchestrator (design/orchestrator.md): it prepares a
// sandbox of the worker kind for a working folder, runs `claude -p` in it once for each step, and
// turns the answer into data. It is built from the same pieces as keel start, and the sandbox is
// registered with the broker as kind "worker", so the worker's token budget and subagent limit
// apply to every agent started in it.

// WorkerSpec is one agent run.
type WorkerSpec struct {
	Role            string   // worker, gate or check: sets KEEL_ROLE for the regulator
	Account         string   // keel account the agent runs as; empty: the first account of the pool
	Prompt          string   // the whole task
	System          string   // appended to Claude's system prompt; empty: the role's default
	Schema          string   // JSON Schema of the answer; empty: the worker answer
	AllowedFiles    []string // files the agent may write (worker); empty: any
	DisallowedTools []string // Claude tools the agent does not get, for example Edit and Write for a reader
	Tools           []string // the only built-in tools the agent gets; empty: the role's list
	Model           string
	Effort          string
	MaxUSD          float64       // second cap next to Keel's token budget; 0: none
	Timeout         time.Duration // 0: 30 minutes
	Resume          string        // session to continue (keel run --mode plan); empty: a new session
}

// Usage counts the tokens of one run, as Claude reports them.
type Usage struct {
	Input      int `json:"input_tokens"`
	CacheWrite int `json:"cache_creation_input_tokens"`
	CacheRead  int `json:"cache_read_input_tokens"`
	Output     int `json:"output_tokens"`
}

// WorkerResult is what one agent run gave back.
type WorkerResult struct {
	Answer     json.RawMessage // the structured answer, valid against the schema
	SessionID  string
	CostUSD    float64
	Usage      Usage
	Turns      int
	DurationMS int
	Denials    int      // tool calls a permission rule refused
	Refused    []string // what each refused call was: tool and command or file
	RefusedSh  []string // the full command line of each refused Bash call
}

// workerAnswerSchema is the answer of a worker: it is the record of the step.
const workerAnswerSchema = `{"type":"object","additionalProperties":false,
"required":["step","status","summary","filesWritten"],
"properties":{
"step":{"type":"string","description":"the step number of the task, for example 1.2"},
"status":{"type":"string","enum":["done","doneWithDeviation","notDone","noTaskBody","noFilesNamed"]},
"summary":{"type":"string","description":"what you did, in one or two sentences"},
"filesWritten":{"type":"array","items":{"type":"string"},"description":"the paths you actually wrote; [] when none"},
"deviation":{"type":"string","description":"how what you did differs from the task body"},
"blocker":{"type":"string","description":"every blocker, resolved or not, and what a constraint stopped you doing"},
"decisionForLaterSteps":{"type":"string","description":"a decision a later step must know"},
"carryForwardDefect":{"type":"string","description":"a defect outside your file boundary, with the step that owns the file"}}}`

const workerSystemPrompt = `You carry out ONE step of a plan. Other agents work beside you on the same working tree.

Your task is in your prompt: the goal, the files you may write, and what to verify. You write those files and no others; Keel refuses an edit outside them. You may read anything.

- Write the failing test first, then the code that makes it pass. Follow the conventions of the code around you.
- Read your files first (git status, git diff): an earlier attempt may have written some. Finish in place; do not start again.
- A defect in a file outside your list is reported in carryForwardDefect, never repaired. Do not build a probe or a copy of the tree.
- Run the verification your task names, once, when the work is done; not the whole suite, no make goal. A refused command comes with advice: follow it and do not try another form of the same command.
- Record nothing with git: no add, commit, stash, checkout. Use git rm or git mv to delete or rename a tracked file.
- At most three attempts at anything. Then stop and report what you tried and the exact message.
- Quality checks run after every edit and tell you what to fix. One says a function that was already above the code health standard got worse, and your task cannot be done without refactoring beyond it: do not refactor outside your task and do not exempt the function; report it as a blocker, with the function and its score.
- Complain loudly where a constraint stops you, and never work around it: put it in blocker, even when you found another way. A loud blocker with the work half done is better than a quiet guess that is finished.

Your answer is the record of the step; nothing else is written for you.`

// agentBasePrompt replaces Claude Code's own system prompt, which is written for an interactive
// session with a person: a factory agent needs a short frame, its role and its task.
const agentBasePrompt = `You are an agent on Keel's factory floor. You run alone, in a sandbox, without a person: nobody answers questions, and your final answer is the JSON object your schema asks for. The current directory is a git worktree of the project; the project's own instructions (CLAUDE.md) follow. Read a file before you change it, keep the conventions of the code around you, and use the tools you have: Read, Grep and Glob to look, Bash for the commands your task names, Edit and Write to change files where you may. Create and change files only with Edit and Write, never through the shell (no redirection into a file, no heredoc): the file boundary and the quality checks run on those tools, and formatting runs by itself after every edit.`

// roleTools are the built-in tools of each role. Every other tool definition would cost every agent
// thousands of tokens of context on every turn without being used.
var roleTools = map[string][]string{
	roleWorker: {"Bash", "Read", "Edit", "Write", "Grep", "Glob"},
	roleGate:   {"Bash", "Read", "Edit", "Write", "Grep", "Glob"},
	roleCheck:  {"Bash", "Read", "Grep", "Glob"},
}

// rolePrompt is the default system prompt text of a role; "" for a role without one yet.
func rolePrompt(role string) string {
	if role == roleWorker {
		return workerSystemPrompt
	}
	return extraRolePrompts[role]
}

func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// claudeArgv is the command that runs the agent: Claude in print mode, answering the schema.
func claudeArgv(spec WorkerSpec, sessionID string) []string {
	schema := spec.Schema
	if schema == "" {
		schema = workerAnswerSchema
	}
	system := spec.System
	if system == "" {
		system = rolePrompt(spec.Role)
	}
	// The prompt comes first: some flags take several values and would swallow a prompt after them.
	argv := []string{"claude", "-p", spec.Prompt, "--output-format", "json", "--json-schema", compactJSON(schema),
		// Bypass mode: Claude's own prompts and shell checks stand down, and Keel's regulator, whose
		// deny holds in this mode, decides every shell command alone (design/smooth-sailing.md).
		"--permission-mode", "bypassPermissions"}
	if spec.Resume != "" {
		argv = append(argv, "--resume", spec.Resume)
	} else {
		argv = append(argv, "--session-id", sessionID)
	}
	tools := spec.Tools
	if len(tools) == 0 {
		tools = roleTools[spec.Role]
	}
	if len(tools) > 0 {
		argv = append(argv, "--tools="+strings.Join(tools, ","))
	}
	if len(spec.DisallowedTools) > 0 {
		argv = append(argv, "--disallowed-tools="+strings.Join(spec.DisallowedTools, ","))
	}
	argv = append(argv, "--system-prompt", strings.TrimSpace(agentBasePrompt+"\n\n"+system))
	if spec.Model != "" {
		argv = append(argv, "--model", spec.Model)
	}
	if spec.Effort != "" {
		argv = append(argv, "--effort", spec.Effort)
	}
	if spec.MaxUSD > 0 {
		argv = append(argv, "--max-budget-usd", fmt.Sprintf("%g", spec.MaxUSD))
	}
	return argv
}

func compactJSON(s string) string {
	var b bytes.Buffer
	if json.Compact(&b, []byte(s)) != nil {
		return s
	}
	return b.String()
}

// agentEnv is the environment the agent's sandbox command gets: the role for the regulator and the
// file boundary for the edit hook.
func agentEnv(spec WorkerSpec, dir string) []string {
	// An agent's turns are seconds apart: the 5-minute prompt cache is enough and costs less to write
	// than the 1-hour cache Claude Code gives a main session.
	env := []string{"KEEL_BOUNDARY_ROOT=" + dir, "FORCE_PROMPT_CACHING_5M=1", "KEEL_KIND=worker"}
	if spec.Role != "" {
		env = append(env, "KEEL_ROLE="+spec.Role)
	}
	if len(spec.AllowedFiles) > 0 {
		env = append(env, "KEEL_ALLOWED_FILES="+strings.Join(spec.AllowedFiles, ","))
	}
	return env
}

// parseClaudeResult reads the JSON that `claude -p --output-format json --json-schema` prints. An
// error result, or an answer that is not the schema's object, is an error.
func parseClaudeResult(raw []byte) (*WorkerResult, error) {
	var r struct {
		Type      string          `json:"type"`
		Subtype   string          `json:"subtype"`
		IsError   bool            `json:"is_error"`
		Result    string          `json:"result"`
		Structure json.RawMessage `json:"structured_output"`
		SessionID string          `json:"session_id"`
		Cost      float64         `json:"total_cost_usd"`
		Usage     Usage           `json:"usage"`
		Turns     int             `json:"num_turns"`
		Duration  int             `json:"duration_ms"`
		Denials   []denial        `json:"permission_denials"`
		Terminal  string          `json:"terminal_reason"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &r); err != nil {
		return nil, fmt.Errorf("the agent printed no result: %v", err)
	}
	out := &WorkerResult{SessionID: r.SessionID, CostUSD: r.Cost, Usage: r.Usage, Turns: r.Turns, DurationMS: r.Duration, Denials: len(r.Denials)}
	for _, d := range r.Denials {
		out.Refused = append(out.Refused, d.String())
		if c, ok := d.Input["command"].(string); ok && d.Tool == "Bash" {
			out.RefusedSh = append(out.RefusedSh, c)
		}
	}
	if r.IsError || r.Subtype != "success" {
		msg := r.Result
		if msg == "" {
			msg = r.Subtype
		}
		return out, fmt.Errorf("the agent stopped without an answer (%s, %s): %s", r.Subtype, r.Terminal, strings.TrimSpace(msg))
	}
	answer := r.Structure
	if len(answer) == 0 || string(answer) == "null" {
		// Without structured output the answer may still be the text of the result.
		answer = json.RawMessage(r.Result)
	}
	var obj map[string]any
	if json.Unmarshal(answer, &obj) != nil || obj == nil {
		return out, errors.New("the agent's answer is not a JSON object")
	}
	out.Answer = answer
	return out, nil
}

// denial is one tool call Claude reports as refused.
type denial struct {
	Tool  string         `json:"tool_name"`
	Input map[string]any `json:"tool_input"`
}

// String names the call in one short line: the tool, and its command, file or pattern.
func (d denial) String() string {
	for _, k := range []string{"command", "file_path", "path", "pattern", "url"} {
		if v, ok := d.Input[k].(string); ok && v != "" {
			v = strings.Join(strings.Fields(v), " ")
			if len(v) > 160 {
				v = v[:160] + "..."
			}
			return d.Tool + ": " + v
		}
	}
	return d.Tool
}

// WorkerAnswer is the typed answer of a worker.
type WorkerAnswer struct {
	Step                  string   `json:"step"`
	Status                string   `json:"status"`
	Summary               string   `json:"summary"`
	FilesWritten          []string `json:"filesWritten"`
	Deviation             string   `json:"deviation,omitempty"`
	Blocker               string   `json:"blocker,omitempty"`
	DecisionForLaterSteps string   `json:"decisionForLaterSteps,omitempty"`
	CarryForwardDefect    string   `json:"carryForwardDefect,omitempty"`
}

// ParseWorkerAnswer decodes and validates a worker's answer. Claude enforces the schema, but the
// orchestrator trusts nothing it will act on.
func ParseWorkerAnswer(raw json.RawMessage) (*WorkerAnswer, error) {
	var a WorkerAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("the worker's answer does not fit: %v", err)
	}
	switch a.Status {
	case "done", "doneWithDeviation", "notDone", "noTaskBody", "noFilesNamed":
	default:
		return nil, fmt.Errorf("the worker's status %q is not one of done, doneWithDeviation, notDone, noTaskBody, noFilesNamed", a.Status)
	}
	if a.Step == "" || a.Summary == "" {
		return nil, errors.New("the worker's answer has no step or no summary")
	}
	if a.FilesWritten == nil {
		a.FilesWritten = []string{}
	}
	return &a, nil
}

// workerPool is a factory floor for one working folder. Several agents can run in it at once, each
// as any of the accounts attached to it (see provider.go).
type workerPool struct {
	name, dir string
	logins    map[string]*sessionAccount
	first     string
}

// newWorkerPool creates (or reuses) the factory floor of a folder and attaches the logins of the
// accounts. An empty account name is the default account. The first account is the pool's default.
func newWorkerPool(dir, profile string, accounts ...string) (*workerPool, error) {
	dir, err := filepath.Abs(dir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		return nil, err
	}
	p := &workerPool{dir: dir, logins: map[string]*sessionAccount{}}
	var logins []*sessionAccount
	if len(accounts) == 0 {
		accounts = []string{""}
	}
	for _, a := range accounts {
		l, err := sessionLogin(a)
		if err != nil {
			return nil, err
		}
		if p.logins[l.name] == nil {
			p.logins[l.name] = l
			logins = append(logins, l)
		}
		if p.first == "" {
			p.first = l.name
		}
	}
	// A factory floor holds no work of its own (the run's worktree is on the host), so a broken one
	// is created again instead of stopping the run.
	recreate := false
	switch existing := sandboxName(dir, profile); sandboxPhase(existing) {
	case "":
	case "Error":
		prog.Log("the factory floor %s is broken (phase Error); creating it again", existing)
		recreate = true
	default:
		prog.Log("reusing the factory floor %s of this project", existing)
	}
	if p.name, err = ensureSandboxKind(dir, profile, recreate, "worker"); err != nil {
		return nil, err
	}
	unlockSandbox()
	if err := attachWorkerAccounts(p.name, logins); err != nil {
		prog.Done("")
		return nil, err
	}
	// The status line of the floor's setup ends here: left running, it redraws under the run's log.
	prog.Done("")
	return p, nil
}

// login returns the attached login of an account name ("" is the first one).
func (p *workerPool) login(account string) (*sessionAccount, error) {
	if account == "" {
		account = p.first
	}
	if l := p.logins[account]; l != nil {
		return l, nil
	}
	return nil, fmt.Errorf("account %q is not attached to the factory floor %s", account, p.name)
}

// asAccount wraps a command so that it runs with the login of the account: the sandbox holds one
// placeholder for each attached account, and the command's login is the chosen one.
func asAccount(account string, command []string) []string {
	script := `CLAUDE_CODE_OAUTH_TOKEN="$` + workerTokenVar(account) + `" exec "$@"`
	return append([]string{"sh", "-c", script, "sh"}, command...)
}

// Run starts one agent in the sandbox and waits for its answer.
func (p *workerPool) Run(ctx context.Context, spec WorkerSpec) (*WorkerResult, error) {
	if spec.Timeout == 0 {
		spec.Timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	bin, err := exec.LookPath("openshell")
	if err != nil {
		return nil, err
	}
	login, err := p.login(spec.Account)
	if err != nil {
		return nil, err
	}
	if err := accountReserve(login.name, time.Now()); err != nil {
		return nil, err
	}
	argv := withEnv([]string{"sandbox", "exec", "--name", p.name, "--workdir", p.dir}, projectEnv(p.dir))
	argv = append(argv, "--env", "KEEL_ACCOUNT="+login.name)
	for _, e := range agentEnv(spec, p.dir) {
		argv = append(argv, "--env", e)
	}
	sid := newUUID()
	if spec.Resume != "" {
		sid = spec.Resume
	}
	argv = append(argv, "--")
	argv = append(argv, asAccount(login.name, claudeArgv(spec, sid))...)
	cmd := exec.CommandContext(ctx, bin, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return &WorkerResult{SessionID: sid}, fmt.Errorf("the agent did not finish within %s", spec.Timeout)
	}
	res, perr := parseClaudeResult(stdout.Bytes())
	if perr != nil {
		// An agent whose account reached the reserve during its work had every later tool call
		// refused: that is the reason, not the empty answer it gave.
		if rerr := accountReserve(login.name, time.Now()); rerr != nil {
			if res == nil {
				res = &WorkerResult{SessionID: sid}
			}
			return res, rerr
		}
		detail := strings.TrimSpace(stderr.String())
		if runErr != nil {
			detail = runErr.Error() + ": " + detail
		}
		if res == nil {
			res = &WorkerResult{SessionID: sid}
		}
		return res, fmt.Errorf("%v (%s)", perr, tail(detail, 400))
	}
	return res, nil
}

func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

// Exec runs a command in the sandbox's working folder and returns its exit code and combined output.
// It is how the orchestrator runs a gate: a program runs the goal, no model reads its output.
func (p *workerPool) Exec(ctx context.Context, command []string, timeout time.Duration) (int, string, error) {
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	bin, err := exec.LookPath("openshell")
	if err != nil {
		return 0, "", err
	}
	argv := withEnv([]string{"sandbox", "exec", "--name", p.name, "--workdir", p.dir}, projectEnv(p.dir))
	argv = append(append(argv, "--"), command...)
	cmd := exec.CommandContext(ctx, bin, argv...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	if ctx.Err() != nil {
		return 124, out.String(), fmt.Errorf("%s did not finish within %s", strings.Join(command, " "), timeout)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), out.String(), nil
	}
	return 0, out.String(), err
}

// Close deletes the factory floor and its broker registration. Its agent home stays.
func (p *workerPool) Close() error {
	if err := openshellRun("sandbox", "delete", p.name); err != nil {
		return err
	}
	if reg, err := loadRegistry(); err == nil && reg.Sandboxes[p.name] != nil {
		return brokerRemove([]string{p.name})
	}
	return nil
}

const workerHelpText = `keel worker: run one agent of the orchestrator in a factory floor (a development tool)

  keel worker run [--worktree <folder>] [--account <a>] [--profile <p>] [--role worker|gate|check]
                  [--allow <files>] [--model <m>] [--effort <e>] [--timeout <minutes>] [--keep]
                  (--prompt-file <file> | -- <prompt>...)

Prepares a sandbox of the worker kind for the folder (default: the current folder), runs Claude in
print mode there with the prompt, and prints what the agent answered: the structured answer, the
session, the tokens and the cost. The sandbox is deleted afterwards unless --keep is given.

  --allow     files the agent may write, comma separated, relative to the folder; others are refused
  --role      sets the regulator's role rules; worker (default) also has the worker's instructions

The agent runs without a person to ask: a shell command that no rule allows is refused. Allow the
project's own test and lint commands first, for example
keel regulate add allow "go test *" --project <folder>
`

func workerCmd(args []string) error {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		fmt.Print(workerHelpText)
		return nil
	}
	if args[0] != "run" {
		return fmt.Errorf("unknown worker command %q (see keel worker --help)", args[0])
	}
	args = args[1:]
	spec := WorkerSpec{Role: roleWorker}
	dir, account, profile, promptFile, keep := ".", "", "android", "", false
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i])
			}
			i++
			return args[i], nil
		}
		var err error
		var v string
		switch args[i] {
		case "--worktree":
			dir, err = next()
		case "--account":
			account, err = next()
		case "--profile":
			profile, err = next()
		case "--role":
			spec.Role, err = next()
		case "--allow":
			if v, err = next(); err == nil {
				spec.AllowedFiles = strings.Split(v, ",")
			}
		case "--model":
			spec.Model, err = next()
		case "--effort":
			spec.Effort, err = next()
		case "--prompt-file":
			promptFile, err = next()
		case "--timeout":
			if v, err = next(); err == nil {
				var m float64
				if _, e := fmt.Sscanf(v, "%g", &m); e != nil || m <= 0 {
					return fmt.Errorf("--timeout needs a number of minutes")
				}
				spec.Timeout = time.Duration(m * float64(time.Minute))
			}
		case "--keep":
			keep = true
		case "--":
			spec.Prompt = strings.Join(args[i+1:], " ")
			i = len(args)
		default:
			return fmt.Errorf("unknown option %s (see keel worker --help)", args[i])
		}
		if err != nil {
			return err
		}
	}
	if validRole(spec.Role) == "" {
		return fmt.Errorf("role must be worker, gate or check")
	}
	if promptFile != "" {
		b, err := os.ReadFile(promptFile)
		if err != nil {
			return err
		}
		spec.Prompt = string(b)
	}
	if strings.TrimSpace(spec.Prompt) == "" {
		return errors.New("give the prompt with --prompt-file <file> or after --")
	}
	pool, err := newWorkerPool(dir, profile, account)
	if err != nil {
		return err
	}
	if !keep {
		defer pool.Close()
	}
	res, runErr := pool.Run(context.Background(), spec)
	if res != nil {
		fmt.Printf("session  %s\ntokens   in %d, cache write %d, cache read %d, out %d\ncost     $%.4f (list price), %d turns, %ds, %d refused tool calls\n",
			res.SessionID, res.Usage.Input, res.Usage.CacheWrite, res.Usage.CacheRead, res.Usage.Output, res.CostUSD, res.Turns, res.DurationMS/1000, res.Denials)
		if len(res.Answer) > 0 {
			var pretty bytes.Buffer
			json.Indent(&pretty, res.Answer, "", "  ")
			fmt.Printf("answer\n%s\n", pretty.String())
		}
	}
	return runErr
}
