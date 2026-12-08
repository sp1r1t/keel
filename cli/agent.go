package main

// keel agent claude runs Claude Code in the folder's sandbox, for programs that start
// Claude themselves, such as Happier (HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude).
// It takes Claude's own arguments, removes those that point at the host, and runs Claude
// in the sandbox with stdin and stdout passed through.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const agentHelp = `keel agent claude - run Claude Code in the folder's sandbox, for other programs

Usage:
  keel agent claude [claude arguments]
  keel-claude [claude arguments]        the same, through the keel-claude link

Programs that start Claude Code themselves can start it through Keel instead. For
Happier, set HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude, for example in a launch
profile, so you choose per session whether it runs sandboxed.

What it does:
  - uses the sandbox of the current folder, creating or starting it if needed;
  - picks the account from KEEL_ACCOUNT, else from CLAUDE_CONFIG_DIR (the account
    whose config dir it is), else the default account;
  - leaves out --debug-file, which names a file on the host;
  - turns Happier's MCP server into an entry that goes through the broker, which lets
    through only tools that act on the session itself (title and goal). Other MCP
    servers in --mcp-config are left out: they would run commands of the host;
  - passes stdin and stdout through, so Happier talks to Claude as usual;
  - while Claude runs, links its transcripts into the projects folder of
    CLAUDE_CONFIG_DIR (default ~/.claude) as hard links, so Happier can resume
    the session. Files already there are never replaced.

Environment:
  KEEL_ACCOUNT        account to use (see keel accounts)
  KEEL_PROFILE        broker profile of the sandbox (default android)
  KEEL_AGENT_LOG      append one line per call to this file (for debugging)
`

func agentCommand(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(agentHelp)
		return nil
	}
	if args[0] != "claude" {
		return fmt.Errorf("unknown agent %q: only claude is supported (see keel agent --help)", args[0])
	}
	return agentClaude(args[1:])
}

func agentClaude(args []string) error {
	project, err := os.Getwd()
	if err == nil {
		project, err = filepath.EvalSymlinks(project)
	}
	if err != nil {
		return err
	}
	acct, err := agentAccount()
	if err != nil {
		return err
	}
	profile := os.Getenv("KEEL_PROFILE")
	if profile == "" {
		profile = "android"
	}
	login, err := sessionLogin(acct)
	if err != nil {
		return err
	}
	sb, err := ensureSandbox(project, profile, false)
	if err != nil {
		return err
	}
	bc, err := loadBrokerConfig()
	if err != nil {
		return err
	}
	claudeArgs, notes, err := agentArgs(args, func(target string) (string, error) {
		id, err := addMCPRoute(sb, target)
		if err != nil {
			return "", err
		}
		_, port, _ := net.SplitHostPort(bc.Listen)
		return "http://host.openshell.internal:" + port + "/v1/mcp/" + id, nil
	})
	if err != nil {
		return err
	}
	for _, n := range notes {
		prog.Log("%s", n)
	}
	agentLog(project, acct, args, claudeArgs)
	bin, argv, err := execArgv(sb, project, login, append([]string{"claude"}, claudeArgs...))
	if err != nil {
		return err
	}
	return runMirrored(bin, argv, filepath.Join(homesRoot(), sb, "projects"), hostClaudeProjects())
}

// hostClaudeProjects is where the calling program looks for Claude's transcripts.
func hostClaudeProjects() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home(), ".claude")
	}
	return filepath.Join(expandHome(dir), "projects")
}

// runMirrored runs Claude in the sandbox as a child process, passing signals on, and
// mirrors its transcripts to the host while it runs. Happier resumes a session by
// looking for its transcript in the host's config dir.
func runMirrored(bin string, argv []string, src, dst string) error {
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case sig := <-sigs:
			cmd.Process.Signal(sig)
		case <-tick.C:
			mirrorTranscripts(src, dst)
		case err := <-done:
			mirrorTranscripts(src, dst)
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				os.Exit(ee.ExitCode())
			}
			return err
		}
	}
}

// mirrorTranscripts makes the sandbox's transcripts visible in the host's projects folder.
// It uses hard links to regular files only: a symbolic link, or a link to one, could be
// swapped by the agent for a link to any file of the host, which the host program would
// then read. A hard link always points at the file the agent wrote. Existing files on the
// host are never replaced.
func mirrorTranscripts(src, dst string) {
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		if strings.Count(rel, string(filepath.Separator)) > 3 {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			os.MkdirAll(target, 0o700)
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		if _, err := os.Lstat(target); err == nil {
			return nil
		}
		os.Link(p, target)
		return nil
	})
}

// agentAccount picks the Keel account for a session started by another program.
func agentAccount() (string, error) {
	if a := os.Getenv("KEEL_ACCOUNT"); a != "" {
		return a, nil
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		return "", nil
	}
	s, err := loadAccounts()
	if err != nil {
		return "", err
	}
	want := filepath.Clean(expandHome(dir))
	for name, a := range s.Accounts {
		if a.ConfigDir != "" && filepath.Clean(expandHome(a.ConfigDir)) == want {
			return name, nil
		}
	}
	return "", nil // not a Keel account's config dir: the default account
}

var happierBridgeURL = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/?$`)

// agentArgs rewrites Claude's arguments for the sandbox. route turns the address of
// Happier's MCP server into the broker URL that reaches it.
func agentArgs(args []string, route func(target string) (string, error)) (out, notes []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		switch name {
		case "--debug-file":
			if !hasValue {
				i++
			}
			continue
		case "--mcp-config":
			if !hasValue {
				if i+1 >= len(args) {
					return nil, nil, errors.New("--mcp-config needs a value")
				}
				i++
				value = args[i]
			}
			cfg, n, err := agentMCPConfig(value, route)
			if err != nil {
				return nil, nil, err
			}
			notes = append(notes, n...)
			if cfg != "" {
				out = append(out, "--mcp-config", cfg)
			}
			continue
		}
		out = append(out, a)
	}
	return out, notes, nil
}

// agentMCPConfig keeps Happier's MCP server, reached through the broker, and leaves out
// all other servers. It returns "" when no server is left.
func agentMCPConfig(value string, route func(string) (string, error)) (string, []string, error) {
	raw := []byte(value)
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		b, err := os.ReadFile(value)
		if err != nil {
			return "", nil, fmt.Errorf("--mcp-config %s: %w", value, err)
		}
		raw = b
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type string            `json:"type"`
			URL  string            `json:"url"`
			Args []string          `json:"args"`
			Env  map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", nil, fmt.Errorf("--mcp-config: %w", err)
	}
	servers := map[string]any{}
	var notes []string
	for name, s := range cfg.MCPServers {
		target := s.URL
		for j, a := range s.Args {
			if a == "--url" && j+1 < len(s.Args) {
				target = s.Args[j+1]
			}
		}
		if target == "" {
			target = s.Env["HAPPIER_HTTP_MCP_URL"]
		}
		if name != "happier" || !happierBridgeURL.MatchString(target) {
			notes = append(notes, fmt.Sprintf("left out MCP server %s: it would run on the host", name))
			continue
		}
		u, err := route(target)
		if err != nil {
			return "", nil, err
		}
		servers[name] = map[string]any{
			"type":    "http",
			"url":     u,
			"headers": map[string]string{"Authorization": "Bearer ${KEEL_HOST_TOKEN}"},
		}
	}
	if len(servers) == 0 {
		return "", notes, nil
	}
	b, err := json.Marshal(map[string]any{"mcpServers": servers})
	return string(b), notes, err
}

func agentLog(project, acct string, in, out []string) {
	path := os.Getenv("KEEL_AGENT_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	short := func(a []string) string {
		s := strings.Join(a, " ")
		if len(s) > 400 {
			s = s[:400] + "…"
		}
		return s
	}
	fmt.Fprintf(f, "%s account=%q\n  in:  %s\n  out: %s\n", project, acct, short(in), short(out))
}
