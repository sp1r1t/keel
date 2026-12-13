package main

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The regulator decides, for each shell command an agent runs, whether to let it through,
// ask the user, or refuse it with advice. It is guidance inside the sandbox, not a security
// boundary: the sandbox and the broker are. A wrong rule costs a wasted step at most, so the
// engine fails open: an error gives no decision. See design/regulator.md.

// Decision of a rule or a whole command line. none: the agent's own permission prompt applies.
type Decision int

const (
	DecNone Decision = iota
	DecAllow
	DecAsk
	DecDeny
)

func (d Decision) String() string {
	return [...]string{"none", "allow", "ask", "deny"}[d]
}

// Cmd is one simple command after wrappers and a system path prefix were removed.
type Cmd struct {
	Words    []string // the program, then its arguments; a word with an expansion keeps its source text
	Dynamic  []bool   // Dynamic[i]: Words[i] holds an expansion ($x, $(...)), so its value is unknown
	Heredoc  bool     // the command reads a heredoc
	Original string   // the command as written, before unwrapping
}

// Context says who runs the command. Role is "" for the main session.
type Context struct {
	Role    string
	Global  *RuleSet // the user's own rules, for every project, or nil
	Project *RuleSet // the folder's own rules (.keel/regulator.json), or nil
}

// Rule is one entry of the ordered list; the first rule that matches a command decides it.
type Rule struct {
	ID       string
	Decision Decision
	Reason   func(c Cmd) string
	Applies  func(ctx Context) bool
	Desc     string // what the rule matches, for keel regulate list
	Match    func(c Cmd) bool
}

// Step is how one command was decided: for explain, logs and tests.
type Step struct {
	Cmd      Cmd
	RuleID   string // "" when no rule matched
	Decision Decision
	Reason   string
}

// Verdict is the decision for a whole command line.
type Verdict struct {
	Decision Decision
	Reason   string // for a deny or ask: the first reason, written to the agent
	Steps    []Step
}

// Regulate decides a command line. Any deny denies the line; else any ask asks; else the line is
// allowed when every command was allowed; else there is no decision.
func Regulate(line string, ctx Context) Verdict {
	return regulateWith(line, ctx, rulesFor(ctx.Global, ctx.Project))
}

func regulateWith(line string, ctx Context, rules []Rule) Verdict {
	cmds, err := parseCommands(line, 0)
	if err != nil {
		return Verdict{Decision: DecDeny, Reason: unreadableReason(err), Steps: []Step{{
			Cmd: Cmd{Original: line}, RuleID: "unreadable-command", Decision: DecDeny, Reason: unreadableReason(err)}}}
	}
	v := Verdict{Decision: DecAllow}
	if len(cmds) == 0 {
		v.Decision = DecNone
	}
	var firstAsk string
	for _, c := range cmds {
		st := Step{Cmd: c}
		for _, r := range rules {
			if r.Applies != nil && !r.Applies(ctx) {
				continue
			}
			if r.Match(c) {
				st.RuleID, st.Decision = r.ID, r.Decision
				if r.Reason != nil {
					st.Reason = r.Reason(c)
				}
				break
			}
		}
		v.Steps = append(v.Steps, st)
		switch st.Decision {
		case DecDeny:
			if v.Decision != DecDeny {
				v.Decision, v.Reason = DecDeny, st.Reason
			}
		case DecAsk:
			if firstAsk == "" {
				firstAsk = st.Reason
			}
			if v.Decision != DecDeny {
				v.Decision = DecAsk
			}
		case DecNone:
			if v.Decision == DecAllow {
				v.Decision = DecNone
			}
		}
	}
	if v.Decision == DecAsk {
		v.Reason = firstAsk
	}
	if v.Decision == DecNone && len(cmds) > 0 && isRole(ctx, unruledRoles...) {
		v.Decision, v.Reason = DecDeny, unruledReasonText
	}
	return v
}

func unreadableReason(err error) string {
	return "This command could not be read safely (" + err.Error() + "). Rewrite it in a simpler form: one command per call, " +
		"quotes balanced, no unusual constructs. For a script, write it to a file and run the file."
}

// parseCommands returns every simple command of a line, including those inside $(...), process
// substitutions, loops and heredoc bodies, and the script of `bash -c`.
func parseCommands(line string, depth int) ([]Cmd, error) {
	if depth > 4 {
		return nil, fmt.Errorf("wrapped shells nested too deeply")
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line), "")
	if err != nil {
		return nil, err
	}
	var out []Cmd
	var walkErr error
	syntax.Walk(f, func(n syntax.Node) bool {
		st, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		c := Cmd{}
		switch x := st.Cmd.(type) {
		case *syntax.CallExpr:
			if len(x.Args) == 0 {
				return true
			}
			for _, w := range x.Args {
				text, dyn := wordText(w)
				c.Words = append(c.Words, text)
				c.Dynamic = append(c.Dynamic, dyn)
			}
		case *syntax.DeclClause: // export, declare, local, readonly, typeset
			c.Words, c.Dynamic = append(c.Words, x.Variant.Value), append(c.Dynamic, false)
			for _, a := range x.Args {
				var src strings.Builder
				_ = syntax.NewPrinter().Print(&src, a)
				c.Words, c.Dynamic = append(c.Words, src.String()), append(c.Dynamic, a.Value != nil && !isLiteralWord(a.Value))
			}
		default:
			return true
		}
		for _, r := range st.Redirs {
			if r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc {
				c.Heredoc = true
			}
		}
		c.Original = strings.Join(c.Words, " ")
		inner, shellScript := unwrap(c)
		if shellScript != "" {
			cmds, err := parseCommands(shellScript, depth+1)
			if err != nil {
				walkErr = err
				return false
			}
			out = append(out, cmds...)
			return true
		}
		out = append(out, inner)
		return true
	})
	return out, walkErr
}

// wordText returns a word's text with quotes removed. dynamic is true when the word has an
// expansion, in which case the text is the source form.
func wordText(w *syntax.Word) (string, bool) {
	var sb strings.Builder
	dynamic := false
	var add func(parts []syntax.WordPart)
	add = func(parts []syntax.WordPart) {
		for _, p := range parts {
			switch x := p.(type) {
			case *syntax.Lit:
				sb.WriteString(unescape(x.Value))
			case *syntax.SglQuoted:
				sb.WriteString(x.Value)
			case *syntax.DblQuoted:
				add(x.Parts)
			default:
				dynamic = true
				var src strings.Builder
				_ = syntax.NewPrinter().Print(&src, p)
				sb.WriteString(src.String())
			}
		}
	}
	add(w.Parts)
	return sb.String(), dynamic
}

// unescape removes the backslashes of an unquoted word: \&\& is &&, and a backslash-newline is nothing.
func unescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func isLiteralWord(w *syntax.Word) bool {
	for _, p := range w.Parts {
		switch p.(type) {
		case *syntax.Lit, *syntax.SglQuoted:
		default:
			return false
		}
	}
	return true
}

var systemBins = map[string]bool{"/usr/bin": true, "/bin": true, "/usr/local/bin": true, "/usr/sbin": true, "/sbin": true}

// unwrap removes wrapper programs (time, nohup, nice, stdbuf, xargs, env, timeout, command) and a
// system path prefix. For `bash -c` and `sh -c` it returns the script to parse instead.
func unwrap(c Cmd) (Cmd, string) {
	for len(c.Words) > 0 {
		prog := c.Words[0]
		if dir := path.Dir(prog); systemBins[dir] && !c.Dynamic[0] {
			prog = path.Base(prog)
			c.Words[0] = prog
		}
		var skip int
		switch prog {
		case "time", "nohup":
			skip = skipFlags(c.Words, 1, nil)
		case "nice":
			skip = skipFlags(c.Words, 1, map[string]bool{"-n": true, "--adjustment": true})
		case "stdbuf":
			skip = skipFlags(c.Words, 1, nil)
		case "xargs":
			skip = skipFlags(c.Words, 1, map[string]bool{"-I": true, "-n": true, "-P": true, "-d": true, "-E": true, "-L": true, "-s": true})
		case "env":
			skip = skipFlags(c.Words, 1, map[string]bool{"-u": true, "-C": true, "-S": true})
			for skip < len(c.Words) && regexp.MustCompile(`^\w+=`).MatchString(c.Words[skip]) {
				skip++
			}
		case "timeout":
			skip = skipFlags(c.Words, 1, map[string]bool{"-s": true, "-k": true, "--signal": true, "--kill-after": true})
			if skip < len(c.Words) { // the duration
				skip++
			}
		case "command":
			if len(c.Words) > 1 && (c.Words[1] == "-v" || c.Words[1] == "-V") {
				return c, ""
			}
			skip = skipFlags(c.Words, 1, nil)
		case "bash", "sh", "zsh", "dash":
			for i := 1; i+1 < len(c.Words); i++ {
				if c.Words[i] == "-c" && !c.Dynamic[i+1] {
					return c, c.Words[i+1]
				}
				if !strings.HasPrefix(c.Words[i], "-") {
					break
				}
			}
			return c, ""
		default:
			return c, ""
		}
		if skip >= len(c.Words) {
			return c, ""
		}
		c.Words, c.Dynamic = c.Words[skip:], c.Dynamic[skip:]
	}
	return c, ""
}

// skipFlags returns the index after the flags that start at i; flags in takesValue consume the next word.
func skipFlags(w []string, i int, takesValue map[string]bool) int {
	for i < len(w) && strings.HasPrefix(w[i], "-") && w[i] != "-" {
		if takesValue[w[i]] {
			i++
		}
		i++
	}
	return i
}

// gitSub returns the git subcommand and its index in c.Words, after the global options -C <dir>, -c <kv>, --no-pager.
func gitSub(c Cmd) (string, int) {
	i := 1
	for i < len(c.Words) {
		switch c.Words[i] {
		case "-C", "-c":
			i += 2
		case "--no-pager", "--no-optional-locks":
			i++
		default:
			return c.Words[i], i
		}
	}
	return "", i
}

func isProg(c Cmd, names ...string) bool {
	if len(c.Words) == 0 || c.Dynamic[0] {
		return false
	}
	for _, n := range names {
		if c.Words[0] == n {
			return true
		}
	}
	return false
}

var variableWord = regexp.MustCompile(`^\$(\{[A-Za-z_]\w*\}|[A-Za-z_]\w*|[0-9@*])$`)

// sleepSeconds returns the seconds of `sleep N[smhd]`, or -1 when it cannot tell.
func sleepSeconds(c Cmd) float64 {
	if len(c.Words) < 2 || c.Dynamic[1] {
		return -1
	}
	s := c.Words[1]
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "m"):
		mult, s = 60, strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "h"):
		mult, s = 3600, strings.TrimSuffix(s, "h")
	case strings.HasSuffix(s, "d"):
		mult, s = 86400, strings.TrimSuffix(s, "d")
	case strings.HasSuffix(s, "s"):
		s = strings.TrimSuffix(s, "s")
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return -1
	}
	return n * mult
}

var gitLocalMutating = map[string]bool{"add": true, "commit": true, "checkout": true, "switch": true, "restore": true,
	"reset": true, "revert": true, "rebase": true, "merge": true, "cherry-pick": true, "clean": true, "mv": true, "rm": true, "stash": true}
var gitReadOnly = map[string]bool{"status": true, "diff": true, "log": true, "show": true, "blame": true, "grep": true,
	"ls-files": true, "check-ignore": true, "rev-parse": true, "describe": true, "shortlog": true, "ls-tree": true, "cat-file": true}

// allowedPrograms read or inspect and change nothing outside the project. Project commands (test,
// build) are not here: they belong to a project's own rules.
var allowedPrograms = []string{"awk", "basename", "cat", "cd", "cmp", "comm", "cut", "date", "df", "diff", "dirname", "du", "echo",
	"false", "fd", "file", "find", "free", "grep", "head", "jq", "keel-plan", "ls", "md5sum", "host", "nproc", "od", "paste", "printf", "ps", "pwd",
	"readlink", "realpath", "rg", "sha256sum", "shasum", "sleep", "sort", "stat", "strings", "tail", "tee", "test", "[", "[[", "tr", "true",
	"uname", "uniq", "uptime", "wc", "which", "whoami", "xxd"}

// Roles of orchestrated agents (see design/orchestrator.md). The role comes from KEEL_ROLE in the
// sandbox. A role adds denies and allows on top of the rules every agent has.
const (
	roleWorker = "worker" // carries out one plan step
	roleGate   = "gate"   // repairs a red gate
	roleCheck  = "check"  // reads the result and tries to refute each claim
	// roleObserve is a measured agent that Keel must not steer (keel agent with KEEL_OBSERVE=1):
	// the regulator records what it would say, and the agent hears none of it.
	roleObserve = "observe"
)

func isRole(ctx Context, roles ...string) bool {
	for _, r := range roles {
		if ctx.Role == r {
			return true
		}
	}
	return false
}

// validRole returns role when it is a known one, else "" (the main session).
func validRole(role string) string {
	for _, r := range []string{roleWorker, roleGate, roleCheck, roleObserve} {
		if role == r {
			return r
		}
	}
	return ""
}

// gitRecording is every git command that changes the index, the tree or the history, plus branch
// and tag. Orchestrated agents never record; the orchestrator's branch is the user's to review.
func gitRecording(c Cmd, allowRmMv bool) bool {
	if !isProg(c, "git") {
		return false
	}
	s, i := gitSub(c)
	if allowRmMv && (s == "rm" || s == "mv") {
		return false
	}
	if s == "stash" && i+1 < len(c.Words) && (c.Words[i+1] == "list" || c.Words[i+1] == "show") {
		return false
	}
	return gitLocalMutating[s] || s == "branch" || s == "tag" || s == "worktree" || s == "apply" || s == "am"
}

func roleRules() []Rule {
	denyFor := func(id string, roles []string, match func(Cmd) bool, reason string) Rule {
		return Rule{ID: id, Decision: DecDeny, Match: match, Reason: func(Cmd) string { return reason },
			Applies: func(ctx Context) bool { return isRole(ctx, roles...) }}
	}
	return []Rule{
		denyFor("role-no-make", []string{roleWorker, roleCheck}, func(c Cmd) bool { return isProg(c, "make") },
			"A make goal is not yours to run: the gate runs the build goals over the merged tree. Run only the verification your task names, "+
				"for example the tests and the linter of your own files."),
		denyFor("role-worker-git", []string{roleWorker}, func(c Cmd) bool { return gitRecording(c, true) },
			"Do not record anything with git: no add, commit, stash, checkout, reset, branch. The orchestrator owns the repository. "+
				"Use git status and git diff to see your changes, and git rm or git mv to delete or rename a tracked file."),
		denyFor("role-git", []string{roleGate, roleCheck}, func(c Cmd) bool { return gitRecording(c, false) },
			"Do not change the tree or the history with git. Read with git status, git diff, git log and git show."),
	}
}

func defaultRules() []Rule {
	rules := append(append(defaultRuleList(), standardRules()...), roleRules()...)
	descs := defaultDescs()
	for id, d := range standardDescs() {
		descs[id] = d
	}
	for i := range rules {
		rules[i].Desc = descs[rules[i].ID]
	}
	return rules
}

func sortedKeys(m map[string]bool) string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return strings.Join(k, ", ")
}

func defaultDescs() map[string]string {
	return map[string]string{
		"sudo":                  "sudo, doas",
		"export-env-var":        "export NAME=value",
		"git-remote":            "git push, pull, fetch, clone",
		"variable-as-command":   "a variable as the command word ($cmd ...)",
		"long-sleep":            "sleep over 30 seconds",
		"interpreter-heredoc":   "python, ruby, perl or node fed a script on stdin",
		"git-stash-readonly":    "git stash list, git stash show",
		"git-mutating-local":    "git " + sortedKeys(gitLocalMutating),
		"git-readonly":          "git " + sortedKeys(gitReadOnly),
		"role-worker-git-rm-mv": "git rm, git mv (role worker)",
		"role-no-make":          "make (roles worker, check)",
		"role-worker-git":       "git commands that record: add, commit, stash, checkout, reset, branch... (role worker; git rm and mv stay allowed)",
		"role-git":              "git commands that record (roles gate, check)",
		"read-and-inspect":      strings.Join(allowedPrograms, ", ") + " (find without -exec or -delete)",
	}
}

func defaultRuleList() []Rule {
	deny := func(id string, match func(Cmd) bool, reason string) Rule {
		return Rule{ID: id, Decision: DecDeny, Match: match, Reason: func(Cmd) string { return reason }}
	}
	return []Rule{
		deny("sudo", func(c Cmd) bool { return isProg(c, "sudo", "doas") },
			"sudo is not available. Do the work without elevated rights, or ask the user."),
		deny("export-env-var", func(c Cmd) bool {
			return isProg(c, "export") && len(c.Words) > 1 && strings.Contains(c.Words[1], "=")
		}, "Do not use `export` to set environment variables. Prefix the command with NAME=VALUE instead, for example `FOO=bar some-command`."),
		{ID: "git-remote", Decision: DecDeny, Match: func(c Cmd) bool {
			if !isProg(c, "git") {
				return false
			}
			s, _ := gitSub(c)
			return s == "push" || s == "pull" || s == "fetch" || s == "clone"
		}, Reason: func(c Cmd) string {
			return "Git operations that use the remote are not done from a sandbox. Give the user `" + c.Original + "` to run themselves, alone in a fenced code block so they can copy it."
		}},
		deny("variable-as-command", func(c Cmd) bool { return variableWord.MatchString(c.Words[0]) },
			"A variable that holds the command to run hides that command from every rule. If it is used once, write the command inline. "+
				"If it is used more than once, define a function, `name() { <command> \"$@\"; }; name <args>`: the function body is judged as a command of its own."),
		deny("long-sleep", func(c Cmd) bool { return isProg(c, "sleep") && sleepSeconds(c) > 30 },
			"A sleep over 30 seconds costs a turn and waits longer than the thing it waits on. Run the command you wait for in the foreground with an explicit timeout, "+
				"or schedule the check for later instead of sleeping."),
		deny("interpreter-heredoc", func(c Cmd) bool { return c.Heredoc && isProg(c, "python", "python3", "ruby", "perl", "node") },
			"Do not feed an interpreter its script from a heredoc. To edit a file, use the editor tool. For a real script, write it to a file first and run the file."),
		{ID: "git-stash-readonly", Decision: DecAllow, Match: func(c Cmd) bool {
			if !isProg(c, "git") {
				return false
			}
			s, i := gitSub(c)
			return s == "stash" && i+1 < len(c.Words) && (c.Words[i+1] == "list" || c.Words[i+1] == "show")
		}},
		{ID: "role-worker-git-rm-mv", Decision: DecAllow, Applies: func(ctx Context) bool { return isRole(ctx, roleWorker) },
			Match: func(c Cmd) bool {
				if !isProg(c, "git") {
					return false
				}
				s, _ := gitSub(c)
				return s == "rm" || s == "mv"
			}},
		{ID: "git-mutating-local", Decision: DecAsk, Match: func(c Cmd) bool {
			if !isProg(c, "git") {
				return false
			}
			s, _ := gitSub(c)
			return gitLocalMutating[s]
		}, Reason: func(Cmd) string {
			return "This git command changes the local repository or working tree. Confirm it, or ask the user to run it."
		}},
		{ID: "git-readonly", Decision: DecAllow, Match: func(c Cmd) bool {
			if !isProg(c, "git") {
				return false
			}
			s, _ := gitSub(c)
			return gitReadOnly[s]
		}},
		{ID: "read-and-inspect", Decision: DecAllow, Match: func(c Cmd) bool {
			if isProg(c, "find") { // find can run or delete things
				for _, w := range c.Words {
					if w == "-exec" || w == "-execdir" || w == "-ok" || w == "-okdir" || w == "-delete" {
						return false
					}
				}
			}
			return isProg(c, allowedPrograms...)
		}},
	}
}

// regulatorHook returns the hook output for a PreToolUse event of the Bash tool, or "" when the
// regulator has no say (another tool, no command, no decision). An allow tells the agent's own
// permission prompt to stand down; its deny and ask rules still apply.
func regulatorHook(in HookInput, ctx Context) string {
	if in.HookEventName != "PreToolUse" || in.ToolName != "Bash" {
		return ""
	}
	var ti struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(in.ToolInput, &ti) != nil || strings.TrimSpace(ti.Command) == "" {
		return ""
	}
	v := Regulate(ti.Command, ctx)
	if v.Decision == DecNone {
		return ""
	}
	reason := v.Reason
	if v.Decision == DecAllow {
		reason = "Keel regulator: every command of this line is routine."
	}
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       v.Decision.String(),
		"permissionDecisionReason": reason,
	}})
	return string(out) + "\n"
}
