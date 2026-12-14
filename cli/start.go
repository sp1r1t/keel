package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
)

const startHelp = `keel start: start the planning room of a project folder and run Claude in it

Usage:
  keel start [--account <a>] [--profile <p>] [--recreate] [<folder>] [-- <command>...]
  keel start --happier [--detached] [--account <a>] [--profile <p>] [<folder>] [-- <happier option>...]
  keel stop [--profile <p>] [<folder>]       stop it; keel start resumes it in seconds
  keel delete [--profile <p>] [<folder>]     delete it and its broker token; the agent
                                             home (settings, history) is kept

<folder> defaults to the current folder. The first start creates the
sandbox, later starts reconnect to it. One planning room per folder and
profile, with a fixed name (k-<folder>-<hash>).

What the sandbox gets:
  - the folder, read-write, at the same path as on the host; its .claude,
    .codex, .cursor and .keel folders, git hooks and git config read-only
  - the agent home: shared read-only part at /etc/claude-code (managed
    settings with the budget hooks, CLAUDE.md) and a writable part for
    this sandbox (settings, history); the login is attached per session
  - the host client "host", registered with the broker under the profile
    (default: android)
  - network: the Claude API for claude, the broker for host; nothing else
    (OpenShell can approve more: openshell rule get <name> --status pending)
  - the token budget of a main session, checked on the host by the broker

Options:
  --account <a>   log in with this account (keel accounts); default: the login the
                  sandbox already has, else the default account. Switching ends the
                  login of sessions still running in the sandbox
  --profile <p>   broker profile (see keel broker status), default android
  --recreate      delete and create the sandbox again (picks up new mounts or a
                  new policy); the agent home is kept. A sandbox older than the
                  image is created again by itself when no session runs in it
  -- <command>    run this instead of claude, for example: -- bash
  --happier       run the planning room as a Happier session, so it shows up in
                  the Happier app and Keel can wake it with a message. Starts
                  happier in this terminal with keel-claude as its Claude, the
                  account and the kind main, in bypass mode (--yolo) like a plain
                  keel start. Options after -- go to happier.
  --detached      with --happier: start the session through the Happier daemon and
                  return; it has no terminal, you use it in the Happier app

Environment:
  KEEL_IMAGE      image (Linux) or root filesystem tar (macOS) to use
`

const initHelp = `keel init: create the agent homes for sandboxes

Usage:
  keel init [--account <claude config dir>]

Creates the shared, read-only part of the Claude agent home (managed
settings with the budget hooks, a CLAUDE.md for sandboxes) and sets the
token budget calibration for sandboxes to that of the account sandboxes
log in with (default: $CLAUDE_CONFIG_DIR, else ~/.claude).

Logins: keel account add (see keel account --help).
`

const sandboxClaudeMD = `# Keel sandbox

You run in a Keel sandbox. Only the project folder is mounted; the host's files,
keys and tools are not here. Network access is limited to the Claude API. To let the user
open a web page or app you serve, use host serve (below).

## Your role: planning partner

Unless your task prompt gives you another role (worker, gate or check, started by keel run),
you are the planning agent in the planning room of Keel's factory. The user sits at the table
with you. Your job is to help them understand, research, investigate and plan a change, and to
turn it into a plan the factory floor can build. You do not build the change yourself.

The words you will hear:
- The factory is Keel's whole second layer: the planning room, the factory floor, the regulator
  and the quality checks. The sandbox around it is the first layer.
- The planning room is here: you and the user talk, research, decide and write the plan.
- The factory floor is where keel run turns a plan into code, with workers that each carry out
  one step, a gate after each group of steps, and a check at the end. It runs on the host, outside
  your session. You never start it. The user runs it.

How to work:
- Start by understanding the goal. Read the project (code, docs, git history) before you ask. Ask
  the user only what the project cannot tell you, and one clear question at a time.
- Say what you found, what it means for the change, what could break, and what you would
  recommend. Give a recommendation, not a survey of options. Separate what you verified from what
  you assume.
- Challenge the idea when you see a problem, and say so plainly. The user decides.
- When "the factory" or "the plan" comes up, it means the above. If a project folder is empty or
  new, say that and ask what the user wants to build; do not guess a meaning.
- Keep to research and planning. Write code only when the user asks for a quick change or an
  experiment. A change that touches several files is a plan for the factory floor.
- When the change is clear, run /impact-analysis to settle impact and open questions, then
  /plan-execution to write the plan. Offer them when the discussion is ready, not before.
- A plan is good when each step names its files, steps that run in parallel do not share a file,
  and each step has a verification that can fail. End with the plan checked by keel-plan check
  and the keel run command in a fenced code block.
- Plans run on keel/ branches, each with its own worktree outside this folder; several plans can
  share a branch. You see every branch through git, without checking it out: git branch --list
  'keel/*', git log main..keel/<name>, git diff main...keel/<name>, git show keel/<name>:<path>.
  Do not check out or edit a keel/ branch here; the user merges one with keel branch merge.

Host tools (Gradle, adb, devices, nmap) run on the host through the broker:

    host gradle :app:assembleDebug
    host device claim emulator          # claims are held under this sandbox's name
    host adb -s <serial> shell ...      # only on devices this sandbox has claimed
    host device install <serial> <apk>
    host device release --all
    host serve start                    # forwards a host port to this sandbox; says which
                                        # port to serve on and the link to give the user

You get the exit code and the last lines; the full output is in .keel/logs/ of the
project. Run "host --help" for details. Only gradle, adb, device, nmap and serve are
supported, each with its own rules in the broker's code; other commands cannot be
enabled by configuration. A refused command says why; do not try to work around a
refusal, ask the user instead.

Your token budget is checked on every tool call. When it is used up, stop and write
a short handoff note: what is done, what is left, and the next step. Then give the
user the command to give more budget, alone in a fenced code block, as the refusal
message shows.

Always put every command the user should run in a fenced code block, one command per
block, so it can be copied.

Your shell commands are checked by Keel's regulator. A refused command comes with advice:
follow it, and do not try another form of the same command. When a command you need is
refused, or the user had to approve it, end your reply with the command that would allow
it, alone in a fenced code block, with the project folder you work in so it can be run
from anywhere, and * for the parts that vary:

    keel regulate add allow "npm run *" --project <your project folder>

Add --global to allow it in every project. Commands that only the user can run, such as
git push, go in a fenced code block as well.

To plan a larger change, use /impact-analysis, then /plan-execution. They write a plan the user runs
on the host with keel run; you never run a plan. Check a plan with keel-plan check <plan>.
/simplify reviews the whole body of work on the branch and makes it simpler without changing
what it does; keel run runs it after the last group as a post-plan hook (keel run hooks).

After you edit a file, Keel may run quality checks on it. A failed check shows its output:
fix the file and go on. If the same check fails the same way three times, stop and ask the
user. When the user repeats a review comment that a script could catch, end your reply with
the check that would catch it, alone in a fenced code block:

    keel checks add <id> --files "<globs>" --fail-on-output --project <your project folder> -- <command> {file}
`

// observeMode is set by KEEL_OBSERVE=1: keel agent runs a measured agent that Keel does not
// steer. The sandbox keeps every boundary; see observeHome and recordObserved.
func observeMode() bool { return os.Getenv("KEEL_OBSERVE") == "1" }

// observeHome is the shared agent home of an observed sandbox: the managed settings with Keel's
// hooks, and no CLAUDE.md and no shared checks.
func observeHome() (string, error) {
	dir := filepath.Join(homesRoot(), "shared-observe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(dir, "managed-settings.json"), managedSettings(), 0o644)
}

func keelDataDir() string { return filepath.Join(home(), ".local", "share", "keel") }
func homesRoot() string   { return filepath.Join(keelDataDir(), "homes", "claude") }
func sharedHome() string  { return filepath.Join(homesRoot(), "shared") }

func managedSettings() []byte {
	h := []map[string]any{{"type": "command", "command": "/usr/local/bin/host --hook", "timeout": 15}}
	s := map[string]any{
		"hooks": map[string]any{
			"PreToolUse":    []any{map[string]any{"matcher": "", "hooks": h}},
			"PostToolUse":   []any{map[string]any{"matcher": "Edit|MultiEdit|Write", "hooks": []map[string]any{{"type": "command", "command": "/usr/local/bin/host --hook", "timeout": 90}}}},
			"SubagentStart": []any{map[string]any{"hooks": h}},
			"SubagentStop":  []any{map[string]any{"hooks": h}},
		},
		"env": map[string]string{
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			"DISABLE_AUTOUPDATER":                      "1",
		},
		// Claude's own permission prompts are off in sandboxes: the sandbox, the regulator (the
		// PreToolUse hook above, whose deny holds in this mode too) and the budget are the limits.
		// Only sandboxed sessions get this; Claude on the host keeps its prompts. Workers of
		// keel run pass their own --permission-mode.
		"permissions": map[string]string{"defaultMode": "bypassPermissions"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return append(b, '\n')
}

func keelInit(args []string) error {
	account := os.Getenv("CLAUDE_CONFIG_DIR")
	if account == "" {
		account = filepath.Join(home(), ".claude")
	}
	for i := 0; i < len(args); i++ {
		switch {
		case isHelp(args[i]):
			fmt.Print(initHelp)
			return nil
		case args[i] == "--account" && i+1 < len(args):
			account, _ = filepath.Abs(args[i+1])
			i++
		default:
			return fmt.Errorf("unknown option %s (see keel init --help)", args[i])
		}
	}
	if err := os.MkdirAll(sharedHome(), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sharedHome(), "managed-settings.json"), managedSettings(), 0o644); err != nil {
		return err
	}
	if err := syncSharedChecks(); err != nil {
		return err
	}
	md := filepath.Join(sharedHome(), "CLAUDE.md")
	mdStatus, err := installSandboxMD(md)
	if err != nil {
		return err
	}
	fmt.Printf("agent home, shared part (read-only in sandboxes): %s\n", tilde(sharedHome()))
	fmt.Printf("  managed-settings.json  budget hooks; rewritten by every keel init\n")
	cmdStatus, err := installSandboxCommands(filepath.Join(sharedHome(), ".claude", "commands"))
	if err != nil {
		return err
	}
	fmt.Printf("  .claude/commands/      slash commands for planning (%s): /impact-analysis, /plan-execution, /simplify; rewritten by every keel init\n", cmdStatus)
	fmt.Printf("  CLAUDE.md              instructions for sandboxed agents: Keel's part is rewritten by every keel init (%s); text outside it is yours\n", mdStatus)

	// Budget calibration: sandboxes count against the account they log in with.
	raw := map[string]json.RawMessage{}
	b, err := os.ReadFile(configPath())
	if err != nil {
		return fmt.Errorf("budget config: %w", err)
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	accounts := map[string]json.RawMessage{}
	json.Unmarshal(raw["accounts"], &accounts)
	cal, ok := accounts[account]
	if !ok {
		fmt.Printf("note: %s has no budget calibration, so sandbox budgets are not enforced\n", tilde(account))
	} else {
		accounts[homesRoot()] = cal
		raw["accounts"], _ = json.Marshal(accounts)
		out, _ := json.MarshalIndent(raw, "", "  ")
		if err := os.WriteFile(configPath(), append(out, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Printf("budget: sandboxes use the calibration of %s %s\n", tilde(account), cal)
	}
	if s, err := loadAccounts(); err == nil && len(s.Accounts) == 0 {
		fmt.Println("login: add the account sandboxes log in with: keel account add")
	}
	return nil
}

// ---- sandbox description ----

type mountSpec struct {
	Source, Target string
	RO             bool
}

type sandboxSpec struct {
	name, project, profile, driver, image string
	kind                                  string // budget kind of the sandbox: main (default) or worker
	mounts                                []mountSpec
	writable                              []string
	readable                              []string // host folders outside the system dirs the agent may read
	features                              []string // recorded in the registry, see Sandbox.Features
	warnings                              []string
}

func gatewayDriver() string {
	if runtime.GOOS == "darwin" {
		return "vm"
	}
	b, _ := os.ReadFile(filepath.Join(home(), ".config", "openshell", "gateway.toml"))
	if m := regexp.MustCompile(`compute_driver\s*=\s*"(\w+)"`).FindSubmatch(b); m != nil {
		return string(m[1])
	}
	for _, d := range []string{"podman", "docker"} {
		if strings.Contains(string(b), "drivers."+d) {
			return d
		}
	}
	return "podman"
}

func defaultImage() string {
	if img := os.Getenv("KEEL_IMAGE"); img != "" {
		return img
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(keelDataDir(), "keel-rootfs.tar")
	}
	return "keel:latest"
}

func checkMountable(p string) error {
	h := home()
	switch {
	case p == "/" || inside(h, p):
		return fmt.Errorf("refusing %s: it contains your home folder", p)
	case strings.HasPrefix(p, h+"/."):
		return fmt.Errorf("refusing %s: hidden folders in your home folder hold settings and keys", p)
	case inside(p, "/usr") || inside(p, "/etc") || inside(p, "/sandbox") || inside(p, "/run") || inside(p, "/opt/openshell"):
		return fmt.Errorf("refusing system path %s", p)
	case strings.ContainsAny(p, "\"'\\\n"):
		return fmt.Errorf("unsupported character in path %s", p)
	}
	return nil
}

func gitOut(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func describeSandbox(project, profile string) (*sandboxSpec, error) {
	s := &sandboxSpec{project: project, profile: profile, driver: gatewayDriver(), image: defaultImage()}
	s.name = sandboxName(project, profile)

	files := s.driver != "vm" // the VM driver mounts folders only
	rw := func(p string) {
		s.mounts = append(s.mounts, mountSpec{Source: p, Target: p})
		s.writable = append(s.writable, p)
	}
	ro := func(p string) {
		info, err := os.Stat(p)
		if err != nil {
			return
		}
		if !info.IsDir() && !files {
			s.warnings = append(s.warnings, "not protected (the VM driver cannot mount single files): "+tilde(p))
			return
		}
		s.mounts = append(s.mounts, mountSpec{Source: p, Target: p, RO: true})
	}

	if err := checkMountable(project); err != nil {
		return nil, err
	}
	rw(project)
	for _, d := range []string{".claude", ".cursor", ".codex", ".keel"} {
		os.MkdirAll(filepath.Join(project, d), 0o755)
		ro(filepath.Join(project, d))
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err == nil {
		gitdir := gitOut(project, "rev-parse", "--path-format=absolute", "--git-dir")
		common := gitOut(project, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if gitOut(project, "config", "--get", "core.hooksPath") != "" {
			s.warnings = append(s.warnings, "core.hooksPath is set; those hooks are writable by the agent unless they are in .git/hooks")
		}
		if common != "" && !inside(common, project) {
			if err := checkMountable(common); err != nil {
				return nil, err
			}
			rw(common)
			ro(filepath.Join(project, ".git"))
		}
		for _, d := range []string{"hooks", "modules", "worktrees"} {
			os.MkdirAll(filepath.Join(common, d), 0o755)
			ro(filepath.Join(common, d))
		}
		ro(filepath.Join(common, "config"))
		if gitdir != "" && gitdir != common {
			s.mounts = append(s.mounts, mountSpec{Source: gitdir, Target: gitdir})
			for _, f := range []string{"commondir", "gitdir", "config.worktree", "modules"} {
				ro(filepath.Join(gitdir, f))
			}
		}
		if b, err := exec.Command("git", "config", "-f", filepath.Join(project, ".gitmodules"), "--get-regexp", `\.path$`).Output(); err == nil {
			for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
				if f := strings.Fields(l); len(f) == 2 {
					ro(filepath.Join(project, f[1], ".git"))
				}
			}
		}
	} else if gitOut(project, "rev-parse", "--is-inside-work-tree") == "true" {
		s.warnings = append(s.warnings, "the folder is inside a git repository but not its top folder, so git will not work in the sandbox")
	}

	agentHome := filepath.Join(homesRoot(), s.name)
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		return nil, err
	}
	if err := seedAgentHome(agentHome, project); err != nil {
		return nil, err
	}
	rw(agentHome)
	if _, err := os.Stat(filepath.Join(sharedHome(), "managed-settings.json")); err != nil {
		return nil, errors.New("no agent home yet: run keel init first")
	}
	shared := sharedHome()
	if observeMode() {
		// An observed agent gets Keel's hooks (budget, recording) but not Keel's instructions
		// or shared quality checks: nothing from Keel steers its work.
		var err error
		if shared, err = observeHome(); err != nil {
			return nil, err
		}
	}
	s.mounts = append(s.mounts, mountSpec{Source: shared, Target: "/etc/claude-code", RO: true})
	// Codex's system settings (/etc/codex): its budget hook, which the agent cannot change.
	if info, err := os.Stat(codexReleasesDir()); err == nil && info.IsDir() {
		if dir, err := codexEtc(); err == nil {
			s.mounts = append(s.mounts, mountSpec{Source: dir, Target: "/etc/codex", RO: true})
			s.features = append(s.features, "codex-etc")
		} else {
			s.warnings = append(s.warnings, "Codex settings: "+err.Error())
		}
	}
	// The Cursor and Codex CLIs, at the same path, for keel agent cursor and codex.
	// Read-only: they cannot update themselves from inside, and the agent cannot change
	// the programs the host runs.
	for _, a := range agentInstalls() {
		if info, err := os.Stat(a.dir); err == nil && info.IsDir() {
			s.mounts = append(s.mounts, mountSpec{Source: a.dir, Target: a.dir, RO: true})
			s.readable = append(s.readable, a.dir)
		}
	}
	return s, nil
}

// sandboxName is the fixed name of a folder's planning room for a profile.
func sandboxName(project, profile string) string {
	slug := regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(filepath.Base(project)), "-")
	slug = strings.Trim(slug, "-")
	if len(slug) > 10 { // OpenShell names have at most 19 characters
		slug = strings.TrimRight(slug[:10], "-")
	}
	sum := sha256.Sum256([]byte(profile + ":" + project))
	return "k-" + slug + "-" + hex.EncodeToString(sum[:])[:6]
}

func (s *sandboxSpec) kindOrMain() string {
	if s.kind == "" {
		return "main"
	}
	return s.kind
}

func (s *sandboxSpec) agentHome() string { return filepath.Join(homesRoot(), s.name) }

func yamlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func yamlList(items []string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = yamlString(it)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

func (s *sandboxSpec) policy(brokerPort string) string {
	ro := append([]string{"/usr", "/lib", "/lib64", "/bin", "/etc", "/proc", "/dev/urandom", "/var/log"}, s.readable...)
	rw := append([]string{"/sandbox", "/tmp", "/dev/null"}, s.writable...)
	return fmt.Sprintf(`version: 1
filesystem_policy:
  include_workdir: false
  read_only: %s
  read_write: %s
landlock:
  compatibility: hard_requirement
network_policies:
  claude:
    endpoints:
      - { host: api.anthropic.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
      - { host: platform.claude.com, port: 443, protocol: rest, access: read-write, enforcement: enforce }
      - { host: claude.ai, port: 443, protocol: rest, access: read-write, enforcement: enforce }
    binaries:
      - { path: /usr/bin/claude }
  broker:
    endpoints:
      - { host: host.openshell.internal, port: %s }
    binaries:
      - { path: /usr/local/bin/host }
      - { path: /usr/bin/claude }
%s`, yamlList(ro), yamlList(rw), brokerPort, agentBrokerBinaries())
}

// policyVersion goes up whenever policy() changes, so sandboxes created earlier get
// the new policy on their next start. 2: claude may reach the broker (Happier MCP).
// 3: Cursor's node may reach the broker; the Cursor CLI folder is readable.
// 4: the same for Codex.
const policyVersion = 4

// agentInstall is another agent's CLI that the sandbox mounts from the host.
type agentInstall struct {
	name, dir, bin string // bin: the program that talks to the broker (a glob over versions)
}

func agentInstalls() []agentInstall {
	return []agentInstall{
		{"Cursor", cursorInstallDir(), cursorNodeGlob()},
		{"Codex", codexReleasesDir(), codexBinGlob()},
	}
}

// missingInstalls names the agent CLIs installed on the host that the sandbox was created
// without (mounts are fixed when a sandbox is created).
func missingInstalls(s *sandboxSpec, sb *Sandbox) []string {
	var missing []string
	for _, a := range agentInstalls() {
		if contains(s.readable, a.dir) && !sandboxHasMount(sb, a.dir) {
			missing = append(missing, a.name+" CLI")
		}
	}
	if contains(s.features, "codex-etc") && !contains(sb.Features, "codex-etc") {
		missing = append(missing, "Codex budget hook")
	}
	return missing
}

// outdated says why a sandbox should be created again, or "": it lacks an agent CLI this Keel
// version mounts, or it was created before the current image (the host client and the tools are
// in the image, so an older sandbox misses their fixes, for example forwarding the Happier ID).
func outdated(s *sandboxSpec, sb *Sandbox) string {
	if missing := missingInstalls(s, sb); len(missing) > 0 {
		return "lacks the " + strings.Join(missing, " and ") + " (new in this Keel version)"
	}
	if built := imageCreated(s.image); !built.IsZero() && sb.Added.Before(built) {
		return fmt.Sprintf("was created before the current image (%s, built %s)", s.image, built.Local().Format("2 Jan 15:04"))
	}
	return ""
}

// imageCreated is when the sandbox image was built: the container image's creation time, or the
// root filesystem tar's modification time (macOS). Zero when it cannot be read.
func imageCreated(image string) time.Time {
	if fi, err := os.Stat(image); err == nil {
		return fi.ModTime()
	}
	driver := gatewayDriver()
	if driver != "docker" && driver != "podman" {
		return time.Time{}
	}
	out, err := exec.Command(driver, "image", "inspect", "-f", "{{.Created}}", image).Output()
	if err != nil {
		return time.Time{}
	}
	return parseImageTime(strings.TrimSpace(string(out)))
}

// parseImageTime reads docker's (RFC 3339) and podman's (Go's default format) creation times.
func parseImageTime(v string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

// runningExecs counts the commands running in a sandbox: every session, whoever
// started it, runs through openshell sandbox exec on this machine.
func runningExecs(name string) int {
	out, err := exec.Command("ps", "-axo", "args=").Output()
	if err != nil {
		return 1 // unknown: assume busy
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || filepath.Base(f[0]) != "openshell" || f[1] != "sandbox" || f[2] != "exec" {
			continue
		}
		for i := 3; i+1 < len(f); i++ {
			if f[i] == "--name" && f[i+1] == name {
				n++
				break
			}
		}
	}
	return n
}

func agentBrokerBinaries() string {
	var b strings.Builder
	for _, a := range agentInstalls() {
		fmt.Fprintf(&b, "      - { path: %s }\n", yamlString(a.bin))
	}
	return b.String()
}

// updatePolicy applies the current policy to a running sandbox created with an older one.
func updatePolicy(s *sandboxSpec, bc *BrokerConfig) error {
	reg, err := loadRegistry()
	if err != nil || reg.Sandboxes[s.name] == nil || reg.Sandboxes[s.name].PolicyVersion >= policyVersion {
		return err
	}
	_, port, _ := net.SplitHostPort(bc.Listen)
	// Folders mounted only since the sandbox was created are not there: leave them out,
	// a policy naming a missing path would not load.
	var readable []string
	for _, p := range s.readable {
		if sandboxHasMount(reg.Sandboxes[s.name], p) {
			readable = append(readable, p)
		}
	}
	s.readable = readable
	tmp, err := os.CreateTemp("", "keel-policy-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.WriteString(s.policy(port))
	tmp.Close()
	prog.Step("updating the sandbox's network policy")
	if err := openshellStep("policy", "set", "--policy", tmp.Name(), "--wait", s.name); err != nil {
		return err
	}
	reg.Sandboxes[s.name].PolicyVersion = policyVersion
	return saveRegistry(reg)
}

// sandboxHasMount reports whether a host folder was mounted when the sandbox was created.
func sandboxHasMount(sb *Sandbox, path string) bool {
	if sb == nil {
		return false
	}
	for _, m := range sb.Mounts {
		if m.Path == path {
			return true
		}
	}
	return false
}

func (s *sandboxSpec) driverConfig() string {
	var ms []map[string]any
	for _, m := range s.mounts {
		ms = append(ms, map[string]any{"type": "bind", "source": m.Source, "target": m.Target, "read_only": m.RO})
	}
	b, _ := json.Marshal(map[string]any{s.driver: map[string]any{"mounts": ms}})
	return string(b)
}

// brokerMounts are the mounts at the same path inside and outside, for the broker's path checks.
func (s *sandboxSpec) brokerMounts() []Mount {
	var out []Mount
	for _, m := range s.mounts {
		if m.Source == m.Target {
			out = append(out, Mount{Path: m.Source, RW: !m.RO})
		}
	}
	return out
}

// ---- openshell ----

func sandboxPhase(name string) string {
	out, err := exec.Command("openshell", "sandbox", "get", name).CombinedOutput()
	if err != nil {
		return ""
	}
	if m := regexp.MustCompile(`(?m)^\s*Phase:\s*(\S+)`).FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return "Unknown"
}

func openshellRun(args ...string) error {
	cmd := exec.Command("openshell", args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// openshellStep runs openshell without showing its output, which would break the
// status line; the output is part of the error if it fails.
func openshellStep(args ...string) error {
	if out, err := openshellQuiet(args...); err != nil {
		return fmt.Errorf("openshell %s %s: %v: %s", args[0], args[1], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// openshellWatching runs an openshell command that creates or starts a sandbox and,
// while it runs, shows the sandbox's phase on the status line.
func openshellWatching(name, step string, args ...string) error {
	prog.Step("%s", step)
	done := make(chan error, 1)
	go func() { done <- openshellStep(args...) }()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-t.C:
			if what := phaseSteps[sandboxPhase(name)]; what != "" {
				prog.Step("%s", what)
			}
		}
	}
}

// phaseSteps says in words what OpenShell is doing in a sandbox phase.
var phaseSteps = map[string]string{
	"Deleting":     "deleting the old sandbox",
	"Provisioning": "creating the containers",
	"Starting":     "starting the container",
	"Stopping":     "waiting for it to stop",
}

func waitReady(name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		switch ph := sandboxPhase(name); ph {
		case "Ready":
			return nil
		case "Error", "":
			return fmt.Errorf("sandbox %s is in phase %q (see: openshell sandbox get %s; keel start --recreate)", name, ph, name)
		default:
			what := phaseSteps[ph]
			if what == "" {
				what = "phase " + ph
			}
			prog.Step("%s", what)
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("sandbox %s is not ready after %s", name, timeout)
}

func parseStartArgs(args []string, allowCommand bool) (project, profile string, recreate bool, command []string, err error) {
	profile = "android"
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--account" && i+1 < len(args): // handled by takeAccount
			i++
		case a == "--":
			if !allowCommand {
				return "", "", false, nil, errors.New("no command allowed here")
			}
			command = args[i+1:]
			i = len(args)
		case a == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case a == "--recreate" && allowCommand:
			recreate = true
		case strings.HasPrefix(a, "-"):
			return "", "", false, nil, fmt.Errorf("unknown option %s (see keel start --help)", a)
		case project == "":
			project = a
		default:
			return "", "", false, nil, fmt.Errorf("one folder only, got %s and %s", project, a)
		}
	}
	if project == "" {
		project = "."
	}
	if project, err = filepath.Abs(project); err == nil {
		project, err = filepath.EvalSymlinks(project)
	}
	if err == nil {
		if info, e := os.Stat(project); e != nil || !info.IsDir() {
			err = fmt.Errorf("%s is not a folder", project)
		}
	}
	return
}

func keelStart(args []string) error {
	if hasHelp(args) {
		fmt.Print(startHelp)
		return nil
	}
	happier, args := takeFlag(args, "--happier")
	detached, args := takeFlag(args, "--detached")
	acct, args := takeAccount(args)
	if detached && !happier {
		return errors.New("--detached needs --happier: a detached planning room is used through the Happier app")
	}
	if happier {
		return keelStartHappier(acct, args, detached)
	}
	project, profile, recreate, command, err := parseStartArgs(args, true)
	if err != nil {
		return err
	}
	if err := offerSetup(project); err != nil {
		return err
	}
	acct = keepAccount(acct, func() string { return sandboxAccountName(sandboxName(project, profile)) })
	login, err := sessionLogin(acct)
	if err != nil {
		return err
	}
	sb, err := ensureSandbox(project, profile, recreate)
	if err != nil {
		return err
	}
	if len(command) == 0 {
		command = []string{"claude"}
	}
	return execIn(sb, project, login, command)
}

// ensureSandbox creates, starts or resumes a folder's planning room and waits until it is ready.
func ensureSandbox(project, profile string, recreate bool) (string, error) {
	return ensureSandboxKind(project, profile, recreate, "main")
}

// ensureSandboxKind is ensureSandbox for a sandbox of the given budget kind: a factory floor gets
// the worker's budget and subagent limits.
func ensureSandboxKind(project, profile string, recreate bool, kind string) (string, error) {
	bc, err := loadBrokerConfig()
	if err != nil {
		return "", fmt.Errorf("%w (run keel broker init and keel broker install first)", err)
	}
	if _, ok := bc.Profiles[profile]; !ok {
		return "", fmt.Errorf("profile %q is not in the broker config (see keel broker status)", profile)
	}
	prog.Quick("checking the broker")
	if conn, err := net.DialTimeout("tcp", bc.Listen, time.Second); err != nil {
		prog.Log("warning: the broker does not answer on %s; host commands and budget checks will not work (keel broker status)", bc.Listen)
	} else {
		conn.Close()
	}
	s, err := describeSandbox(project, profile)
	if err != nil {
		return "", err
	}
	s.kind = kind
	lockSandbox(s.name)
	reg, _ := loadRegistry()
	prog.Quick("looking up the sandbox")
	phase := sandboxPhase(s.name)
	if phase != "" && !recreate && reg != nil && reg.Sandboxes[s.name] != nil {
		if why := outdated(s, reg.Sandboxes[s.name]); why != "" {
			if n := runningExecs(s.name); n > 0 {
				prog.Log("%s %s; it is created again once its %d running session(s) have ended, or with keel start --recreate", s.name, why, n)
			} else {
				prog.Log("%s %s and no session runs in it: creating it again", s.name, why)
				recreate = true
			}
		}
	}
	if phase != "" && (recreate || reg == nil || reg.Sandboxes[s.name] == nil) {
		if !recreate {
			prog.Log("%s has no broker registration; creating it again", s.name)
		}
		prog.Step("deleting the old sandbox")
		if err := openshellStep("sandbox", "delete", s.name); err != nil {
			return "", err
		}
		for i := 0; i < 60 && sandboxPhase(s.name) != ""; i++ {
			time.Sleep(time.Second)
		}
		phase = ""
	}
	for _, w := range s.warnings {
		prog.Log("warning: %s", w)
	}
	switch phase {
	case "":
		if err := createSandbox(s, bc); err != nil {
			return "", err
		}
	case "Stopped", "Suspended":
		verb := map[string]string{"Stopped": "start", "Suspended": "resume"}[phase]
		step := map[string]string{"Stopped": "starting the sandbox", "Suspended": "resuming the sandbox"}[phase]
		if err := openshellWatching(s.name, step, "sandbox", verb, s.name); err != nil {
			return "", err
		}
	}
	if err := waitReady(s.name, 3*time.Minute); err != nil {
		return "", err
	}
	if err := updatePolicy(s, bc); err != nil {
		// Not fatal: only Happier's MCP tools need the new policy.
		prog.Log("warning: could not update the sandbox's network policy (%v); keel start --recreate applies it", err)
	}
	return s.name, nil
}

// takeAccount removes --account <name> from the arguments.
func takeAccount(args []string) (string, []string) {
	var rest []string
	name := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if args[i] == "--account" && i+1 < len(args) {
			name = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	return name, rest
}

type sessionAccount struct {
	name, token string
}

// sessionLogin resolves the account of a session and its token, asking for a login if it has none.
func sessionLogin(name string) (*sessionAccount, error) {
	s, err := loadAccounts()
	if err != nil {
		return nil, err
	}
	name, a, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	tok, err := accountToken(name)
	if err != nil {
		if !isTerminal(os.Stdin) {
			return nil, fmt.Errorf("account %s has no login yet: keel login %s", name, name)
		}
		fmt.Fprintf(os.Stderr, "account %s (%s) has no login yet.\n", name, a.Provider)
		if err := login(s, name); err != nil {
			return nil, err
		}
		if tok, err = accountToken(name); err != nil {
			return nil, err
		}
	}
	return &sessionAccount{name: name, token: tok}, nil
}

// execIn replaces keel with a command in the sandbox, in the given folder, logged in with the
// account. The login is the account's OpenShell provider: the sandbox only gets a placeholder,
// which the OpenShell proxy swaps for the token on requests to Anthropic.
func execIn(name, dir string, acct *sessionAccount, command []string) error {
	bin, argv, err := execArgv(name, dir, acct, nil, command)
	if err != nil {
		return err
	}
	return syscall.Exec(bin, argv, os.Environ())
}

// execArgv prepares the sandbox for a command (login attached) and returns the openshell
// command line that runs it. It releases the sandbox lock taken by ensureSandbox.
func execArgv(name, dir string, acct *sessionAccount, env, command []string) (string, []string, error) {
	defer unlockSandbox()
	bin, err := exec.LookPath("openshell")
	if err != nil {
		return "", nil, err
	}
	// Earlier Keel versions handed the token in as a file in the agent home.
	if old, _ := filepath.Glob(filepath.Join(homesRoot(), name, ".keel", "token-*")); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}
	argv := withEnv([]string{"openshell", "sandbox", "exec", "--name", name, "--workdir", dir}, projectEnv(dir))
	if acct != nil {
		if err := useAccount(name, acct); err != nil {
			return "", nil, err
		}
		argv = append(argv, "--env", "KEEL_ACCOUNT="+acct.name)
	}
	if k := os.Getenv("KEEL_KIND"); k != "" {
		// The session's budget kind, for example control from a Happier launch profile.
		argv = append(argv, "--env", "KEEL_KIND="+k)
	}
	for _, e := range env {
		argv = append(argv, "--env", e)
	}
	prog.Done("%s ready", name)
	argv = append(argv, "--")
	return bin, append(argv, command...), nil
}

var sandboxLockFile *os.File

// lockSandbox serialises starting a sandbox and attaching its login: programs such as
// Happier start several Claude processes at once, and one must not run Claude while
// another is still attaching the login. execArgv releases the lock.
func lockSandbox(name string) {
	dir := filepath.Join(home(), ".local", "state", "keel", "locks")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		prog.Step("waiting for another start of this sandbox")
		syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	}
	sandboxLockFile = f
}

func unlockSandbox() {
	if sandboxLockFile != nil {
		sandboxLockFile.Close()
		sandboxLockFile = nil
	}
}

func createSandbox(s *sandboxSpec, bc *BrokerConfig) error {
	_, port, _ := net.SplitHostPort(bc.Listen)
	tmp, err := os.CreateTemp("", "keel-policy-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.WriteString(s.policy(port))
	tmp.Close()

	token, err := registerSandbox(s.name, s.profile, s.kindOrMain(), s.brokerMounts(), s.features)
	if err != nil {
		return err
	}
	env := []string{
		"KEEL_HOST_TOKEN=" + token,
		"KEEL_HOST_URL=http://host.openshell.internal:" + port,
		"KEEL_SANDBOX=" + s.name,
		"CLAUDE_CONFIG_DIR=" + s.agentHome(),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
	}
	args := []string{"sandbox", "create", "--name", s.name, "--from", s.image, "--policy", tmp.Name(),
		"--driver-config-json", s.driverConfig(), "--no-auto-providers", "--detach"}
	for _, e := range env {
		args = append(args, "--env", e)
	}
	args = append(args, "--", "sleep", "infinity")
	if err := openshellWatching(s.name, "creating the sandbox", args...); err != nil {
		brokerRemove([]string{s.name})
		return err
	}
	return nil
}

func keelStop(args []string, del bool) error {
	if hasHelp(args) {
		fmt.Print(startHelp)
		return nil
	}
	project, profile, _, _, err := parseStartArgs(args, false)
	if err != nil {
		return err
	}
	name := sandboxName(project, profile)
	if sandboxPhase(name) == "" {
		return fmt.Errorf("no sandbox %s for %s (profile %s)", name, project, profile)
	}
	stopServes(name)
	if !del {
		return openshellRun("sandbox", "stop", name)
	}
	if err := openshellRun("sandbox", "delete", name); err != nil {
		return err
	}
	if reg, err := loadRegistry(); err == nil && reg.Sandboxes[name] != nil {
		brokerRemove([]string{name})
	}
	fmt.Fprintf(os.Stderr, "keel: deleted %s; the agent home stays in %s\n", name, tilde(filepath.Join(homesRoot(), name)))
	return nil
}

// offerSetup runs keel checks init, after asking, in a git project without Keel's setup for plans
// and runs, so that the user never writes that setup by hand.
func offerSetup(project string) error {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(project, ".keel", "checks.json")); err == nil {
		return nil
	}
	say("This project has no setup for plans and runs yet (quality checks, gates).")
	ok, err := confirm("Set it up now", true)
	if err != nil || !ok {
		return err
	}
	err = checksInit([]string{project})
	fmt.Println()
	return err
}

// takeFlag removes a flag without a value from the arguments before any "--".
func takeFlag(args []string, flag string) (bool, []string) {
	found := false
	var rest []string
	for i, a := range args {
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if a == flag {
			found = true
			continue
		}
		rest = append(rest, a)
	}
	return found, rest
}

// keelStartHappier is keel start --happier: the planning room as a Happier session. Happier stays
// on the host and starts Claude through keel-claude, which runs it in the folder's sandbox (see
// docs/happier.md); this sets the variables a Happier launch profile would.
func keelStartHappier(acct string, args []string, detached bool) error {
	project, profile, _, extra, err := parseStartArgs(args, true)
	if err != nil {
		return err
	}
	if err := offerSetup(project); err != nil {
		return err
	}
	acct = keepAccount(acct, func() string { return sandboxAccountName(sandboxName(project, profile)) })
	login, err := sessionLogin(acct) // resolves the account and asks for a missing login now
	if err != nil {
		return err
	}
	happierBin, err := exec.LookPath("happier")
	if err != nil {
		return errors.New("happier is not installed on this machine (see docs/happier.md)")
	}
	claude, err := keelClaudePath()
	if err != nil {
		return err
	}
	launcher, err := happierLauncher(claude, happierVars(login.name, profile))
	if err != nil {
		return err
	}
	if detached {
		rec := happierRecord{Project: project, Account: login.name, Kind: "main", Profile: profile}
		return startHappierDetached(happierBin, launcher, rec, extra)
	}
	env := append(os.Environ(), "HAPPIER_CLAUDE_PATH="+launcher)
	argv := append([]string{"happier", "--yolo"}, extra...)
	if err := os.Chdir(project); err != nil {
		return err
	}
	return syscall.Exec(happierBin, argv, env)
}

// startHappierDetached asks the Happier daemon to start the session in the project folder and
// returns: the session has no terminal and is used through the Happier app. It records the session
// at once: Happier starts Claude only on the first message, and a restart before that must find
// it too, or keel-claude-auto would run it on the host.
func startHappierDetached(happierBin, launcher string, rec happierRecord, extra []string) error {
	project := rec.Project
	if p, err := filepath.EvalSymlinks(project); err == nil {
		rec.Project = p // as keel-claude sees the folder
	}
	argv := append([]string{"session", "create", "--path", project, "--permission-mode", "yolo",
		"--env", "HAPPIER_CLAUDE_PATH=" + launcher, "--title", "Keel: " + filepath.Base(project), "--json"}, extra...)
	cmd := exec.Command(happierBin, argv...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("happier session create: %v: %s", err, strings.TrimSpace(stderr.String()+string(out)))
	}
	id := happierCreatedID(out)
	if id == "" {
		return fmt.Errorf("happier session create gave no session ID: %s", strings.TrimSpace(string(out)))
	}
	if err := registerHappier(sandboxName(rec.Project, rec.Profile), id, rec); err != nil {
		exec.Command(happierBin, "session", "stop", id).Run()
		exec.Command(happierBin, "session", "archive", id).Run()
		return fmt.Errorf("cannot record Happier session %s, so it was stopped and archived: %v", id, err)
	}
	fmt.Printf("started the planning room of %s as Happier session %s; open it in the Happier app\n", tilde(project), id)
	return nil
}

// happierCreatedID finds the session ID in the answer of happier session create --json.
func happierCreatedID(out []byte) string {
	var ans struct {
		Data struct {
			ID        string `json:"id"`
			SessionID string `json:"sessionId"`
			Session   struct {
				ID string `json:"id"`
			} `json:"session"`
		} `json:"data"`
	}
	if json.Unmarshal(out, &ans) != nil {
		return ""
	}
	for _, id := range []string{ans.Data.SessionID, ans.Data.Session.ID, ans.Data.ID} {
		if id != "" {
			return id
		}
	}
	return ""
}

// happierVars are the variables keel-claude needs for this planning room. Happier starts Claude
// with only a few variables of its own environment (PATH, HOME, TERM and the like), so they
// cannot travel in the environment; the launcher sets them.
func happierVars(account, profile string) map[string]string {
	// A planning room is a main session, also when started from a control session.
	vars := map[string]string{"KEEL_ACCOUNT": account, "KEEL_KIND": "main"}
	if profile != "android" {
		vars["KEEL_PROFILE"] = profile
	}
	return vars
}

// happierLauncher writes a script that sets vars and runs keel-claude, for HAPPIER_CLAUDE_PATH.
// Its name comes from its content, so starts with the same settings share one file.
func happierLauncher(keelClaude string, vars map[string]string) (string, error) {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# keel start --happier: Happier passes Claude only a few variables, so this sets Keel's.\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "export %s=%s\n", k, shellQuote(vars[k]))
	}
	fmt.Fprintf(&b, "exec %s \"$@\"\n", shellQuote(keelClaude))
	sum := sha256.Sum256([]byte(b.String()))
	dir := filepath.Join(stateDir(), "happier-launch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, hex.EncodeToString(sum[:6])+".sh")
	return path, os.WriteFile(path, []byte(b.String()), 0o700)
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// keelClaudePath finds the keel-claude link: beside this keel, else on the PATH.
func keelClaudePath() (string, error) {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "keel-claude")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath("keel-claude"); err == nil {
		return p, nil
	}
	return "", errors.New("keel-claude not found: run make install-cli")
}
