package main

// keel agent claude and keel agent cursor run an agent in the folder's sandbox, for
// programs that start the agent themselves, such as Happier
// (HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude, HAPPIER_CURSOR_PATH=~/.local/bin/keel-cursor).
// They take the agent's own arguments, remove what points at the host, and run the agent
// in the sandbox with stdin and stdout passed through.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const agentHelp = `keel agent - run an agent in the folder's sandbox, for other programs

Usage:
  keel agent claude [claude arguments]
  keel-claude [claude arguments]        the same, through the keel-claude link
  keel-claude-auto [claude arguments]   the session's sandbox if keel-claude ran it,
                                        else the host's claude (see keel happier)
  keel agent cursor [cursor-agent arguments]
  keel-cursor [cursor-agent arguments]  the same, through the keel-cursor link
  keel agent codex [codex arguments]
  keel-codex [codex arguments]          the same, through the keel-codex link

Programs that start Claude Code themselves can start it through Keel instead. For
Happier, set HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude, for example in a launch
profile, so you choose per session whether it runs sandboxed.

What it does:
  - uses the sandbox of the current folder, creating or starting it if needed;
  - picks the account from KEEL_ACCOUNT, else from CLAUDE_CONFIG_DIR (the account
    whose config dir it is), else the default account;
  - leaves out --debug-file, which names a file on the host;
  - passes a --settings file of the host as inline JSON, without its hooks;
  - turns Happier's MCP server into an entry that goes through the broker, which lets
    through only tools that act on the session itself (title and goal). Other MCP
    servers in --mcp-config are left out: they would run commands of the host;
  - passes stdin and stdout through, so Happier talks to Claude as usual;
  - while Claude runs, links its transcripts into the projects folder of
    CLAUDE_CONFIG_DIR (default ~/.claude) as hard links, so Happier can resume
    the session. Files already there are never replaced.

Cursor (keel agent cursor; for Happier, HAPPIER_CURSOR_PATH=~/.local/bin/keel-cursor):
  - runs the Cursor CLI installed on the host (~/.local/share/cursor-agent, mounted
    read-only), so it cannot update itself in the sandbox: update it on the host;
  - logs in with the host's Cursor login through the OpenShell provider
    keel-agent-cursor: the sandbox only gets a placeholder, and the proxy adds the
    token to requests to Cursor's servers. The login is updated when the host's changes;
  - keeps Cursor's settings in the agent home (CURSOR_CONFIG_DIR), with HTTP/1 for
    the agent connection, which the OpenShell proxy needs;
  - rewrites the MCP servers Happier hands over in the ACP stream like for Claude;
  - is not limited by the token budget: Cursor does not report its usage locally.

Codex (keel agent codex; for Happier, HAPPIER_CODEX_APP_SERVER_BIN=~/.local/bin/keel-codex):
  - runs the host's standalone Codex release (~/.codex/packages/standalone/releases,
    mounted read-only); update it on the host;
  - logs in with the host's ChatGPT login (~/.codex/auth.json, or CODEX_HOME) through
    the OpenShell provider keel-agent-codex: the sandbox only gets a placeholder. The
    refresh token stays on the host: Keel refreshes the login there when the access
    token has less than four days left, and writes it back to the host's auth.json;
  - keeps Codex's home in the agent home (CODEX_HOME);
  - rewrites -c mcp_servers.* like --mcp-config for Claude;
  - for codex app-server --listen unix://PATH (Happier), runs the app-server in the
    sandbox and serves PATH on the host, passing each connection through;
  - limits the session to its kind's share of Codex's own 5-hour window (a hook
    in the read-only /etc/codex asks the broker before every tool call).
  Sandboxes created without Cursor or Codex support are created again by themselves
  on the next start when no session runs in them (else: keel start --recreate).

Environment:
  KEEL_ACCOUNT        account to use for Claude (see keel accounts)
  KEEL_PROFILE        broker profile of the sandbox (default android)
  KEEL_AGENT_LOG      append one line per call to this file (for debugging)
`

func agentCommand(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(agentHelp)
		return nil
	}
	switch args[0] {
	case "claude":
		return agentClaude(args[1:])
	case "claude-auto":
		return agentClaudeAuto(args[1:])
	case "cursor":
		err := agentCursor(args[1:])
		if err != nil && contains(args[1:], "acp") && !isTerminal(os.Stdin) {
			// Happier would only say "Provider reported an error" and start Cursor again
			// and again: answer as an agent instead, with the reason as its reply.
			prog.Done("")
			fmt.Fprintf(os.Stderr, "keel: %v\n", err)
			return acpErrorAgent(os.Stdin, os.Stdout, err)
		}
		return err
	case "codex":
		err := agentCodex(args[1:])
		if err != nil && len(args) > 1 && args[1] == "app-server" {
			if i := listenArg(args[1:]); i >= 0 {
				if sock, ok := strings.CutPrefix(args[1:][i], "unix://"); ok && sock != "" {
					prog.Done("")
					fmt.Fprintf(os.Stderr, "keel: %v\n", err)
					return codexErrorServer(sock, err)
				}
			}
		}
		return err
	}
	return fmt.Errorf("unknown agent %q: claude, cursor or codex (see keel agent --help)", args[0])
}

// agentProject is the current folder, which programs such as Happier set to the session's folder.
func agentProject() (string, error) {
	project, err := os.Getwd()
	if err == nil {
		project, err = filepath.EvalSymlinks(project)
	}
	return project, err
}

func agentProfile() string {
	if p := os.Getenv("KEEL_PROFILE"); p != "" {
		return p
	}
	return "android"
}

// mcpRouter returns a function that registers a broker route for a Happier MCP server
// and returns the URL that reaches it from the sandbox.
func mcpRouter(sb string) (func(string) (string, error), error) {
	bc, err := loadBrokerConfig()
	if err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(bc.Listen)
	return func(target string) (string, error) {
		id, err := addMCPRoute(sb, target)
		if err != nil {
			return "", err
		}
		return "http://host.openshell.internal:" + port + "/v1/mcp/" + id, nil
	}, nil
}

func agentCursor(args []string) error {
	project, err := agentProject()
	if err != nil {
		return err
	}
	bin, err := cursorBinary()
	if err != nil {
		return err
	}
	sb, err := ensureSandbox(project, agentProfile(), false)
	if err != nil {
		return err
	}
	reg, err := loadRegistry()
	if err != nil {
		unlockSandbox()
		return err
	}
	if !sandboxHasMount(reg.Sandboxes[sb], cursorInstallDir()) {
		unlockSandbox()
		return needsRecreate(sb, project, "Cursor")
	}
	if err := useCursorLogin(sb); err != nil {
		unlockSandbox()
		return err
	}
	config := filepath.Join(homesRoot(), sb, "cursor")
	if err := cursorConfig(config); err != nil {
		unlockSandbox()
		return err
	}
	route, err := mcpRouter(sb)
	if err != nil {
		unlockSandbox()
		return err
	}
	agentLog(project, "cursor", args, args)
	shell, argv, err := execArgv(sb, project, nil, []string{"CURSOR_CONFIG_DIR=" + config}, append([]string{bin}, args...))
	if err != nil {
		return err
	}
	if isTerminal(os.Stdin) { // used by hand: no ACP stream to rewrite
		return syscall.Exec(shell, argv, os.Environ())
	}
	out := &lineWriter{w: os.Stdout}
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(rewriteACP(os.Stdin, pw, out, route))
	}()
	return runAgent(shell, argv, pr, out, nil)
}

// lineWriter writes whole lines only, so lines Keel writes itself never land inside a
// line of the agent's output.
type lineWriter struct {
	mu  sync.Mutex
	w   io.Writer
	buf []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if i := bytes.LastIndexByte(l.buf, '\n'); i >= 0 {
		if _, err := l.w.Write(l.buf[:i+1]); err != nil {
			return 0, err
		}
		l.buf = append(l.buf[:0], l.buf[i+1:]...)
	}
	return len(p), nil
}

func (l *lineWriter) Line(b []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.w.Write(append(b, '\n'))
}

// cursorBinary finds the host's Cursor CLI, which must be the one installed in
// ~/.local/share/cursor-agent: that folder is what the sandbox mounts.
func cursorBinary() (string, error) {
	versions := filepath.Join(cursorInstallDir(), "versions")
	if p, err := exec.LookPath("cursor-agent"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil && inside(real, versions) {
			return real, nil
		}
	}
	// The newest version folder (names start with the date).
	entries, _ := os.ReadDir(versions)
	for i := len(entries) - 1; i >= 0; i-- {
		p := filepath.Join(versions, entries[i].Name(), "cursor-agent")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no Cursor CLI in %s (install it with curl https://cursor.com/install -fsS | bash)", tilde(cursorInstallDir()))
}

// cursorConfig makes Cursor's settings folder in the agent home and turns on HTTP/1 for
// the agent connection: over HTTP/2 the OpenShell proxy, which adds the login, fails the
// TLS handshake ("no application protocol").
func cursorConfig(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "cli-config.json")
	cfg := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &cfg) != nil {
			cfg = map[string]any{}
		}
	}
	network, _ := cfg["network"].(map[string]any)
	if network == nil {
		network = map[string]any{}
	}
	if network["useHttp1ForAgent"] == true {
		return nil
	}
	network["useHttp1ForAgent"] = true
	cfg["network"] = network
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// rewriteACP copies an ACP stream (one JSON-RPC message per line) from the calling
// program to the agent and rewrites the MCP servers of new and loaded sessions: Happier's
// own server goes through the broker, others are left out, since they would run on the host.
//
// It also answers authenticate itself: Cursor counts as logged in only when its stored
// token is an unexpired JWT, which the sandbox's placeholder is not, so Cursor would start
// a browser login. Its requests are logged in all the same, through the proxy.
func rewriteACP(in io.Reader, out io.Writer, reply *lineWriter, route func(string) (string, error)) error {
	r := bufio.NewReaderSize(in, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if bytes.Contains(line, []byte(`"authenticate"`)) {
				var m rpcMessage
				if json.Unmarshal(line, &m) == nil && m.Method == "authenticate" && len(m.ID) > 0 {
					b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
					reply.Line(b)
					line = nil
				}
			}
			if bytes.Contains(line, []byte(`"mcpServers"`)) {
				line = rewriteACPLine(line, route)
			}
			if _, werr := out.Write(line); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func rewriteACPLine(line []byte, route func(string) (string, error)) []byte {
	d := json.NewDecoder(bytes.NewReader(line))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil {
		return line
	}
	params, _ := m["params"].(map[string]any)
	servers, ok := params["mcpServers"].([]any)
	if !ok {
		return line
	}
	kept := []any{}
	for _, raw := range servers {
		srv, _ := raw.(map[string]any)
		name, _ := srv["name"].(string)
		target, _ := srv["url"].(string)
		if args, ok := srv["args"].([]any); ok {
			for j, a := range args {
				if a == "--url" && j+1 < len(args) {
					target, _ = args[j+1].(string)
				}
			}
		}
		if env, ok := srv["env"].([]any); ok && target == "" {
			for _, e := range env {
				if em, ok := e.(map[string]any); ok && em["name"] == "HAPPIER_HTTP_MCP_URL" {
					target, _ = em["value"].(string)
				}
			}
		}
		if name != "happier" || !happierBridgeURL.MatchString(target) {
			prog.Log("left out MCP server %s: it would run on the host", name)
			continue
		}
		u, err := route(target)
		if err != nil {
			prog.Log("left out MCP server %s: %v", name, err)
			continue
		}
		kept = append(kept, map[string]any{"type": "http", "name": name, "url": u, "headers": []any{}})
	}
	params["mcpServers"] = kept
	b, err := json.Marshal(m)
	if err != nil {
		return line
	}
	return append(b, '\n')
}

func agentClaude(args []string) error {
	project, err := agentProject()
	if err != nil {
		return err
	}
	acct, err := agentAccount()
	if err != nil {
		return err
	}
	login, err := sessionLogin(acct)
	if err != nil {
		return err
	}
	sb, err := ensureSandbox(project, agentProfile(), false)
	if err != nil {
		return err
	}
	route, err := mcpRouter(sb)
	if err != nil {
		unlockSandbox()
		return err
	}
	claudeArgs, notes, err := agentArgs(args, route)
	if err != nil {
		unlockSandbox()
		return err
	}
	for _, n := range notes {
		prog.Log("%s", n)
	}
	agentLog(project, acct, args, claudeArgs)
	var env []string
	if observeMode() {
		env = []string{"KEEL_ROLE=" + roleObserve, "KEEL_CHECKS_SHARED=/etc/claude-code/checks.json"}
		prog.Log("observe mode: Keel records what its regulator would say and does not steer the agent")
	}
	if id := os.Getenv("HAPPIER_SESSION_ID"); id != "" {
		// So the budgeteer can wake the session (the broker accepts the ID from this sandbox only),
		// and so keel-claude-auto runs it here again when Happier restarts it.
		rec := happierRecord{Project: project, Account: login.name, Kind: os.Getenv("KEEL_KIND"), Profile: agentProfile()}
		if err := registerHappier(sb, id, rec); err != nil {
			prog.Log("budget: cannot register the Happier session: %v", err)
		} else {
			env = append(env, "KEEL_HAPPIER_SESSION="+id)
		}
	}
	bin, argv, err := execArgv(sb, project, login, env, append([]string{"claude"}, claudeArgs...))
	if err != nil {
		return err
	}
	src, dst := filepath.Join(homesRoot(), sb, "projects"), hostClaudeProjects()
	return runAgent(bin, argv, os.Stdin, nil, func() { mirrorTranscripts(src, dst) })
}

// hostClaudeProjects is where the calling program looks for Claude's transcripts.
func hostClaudeProjects() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home(), ".claude")
	}
	return filepath.Join(expandHome(dir), "projects")
}

// runAgent runs the agent in the sandbox as a child process, passing signals on, and calls
// tick every few seconds and at the end. For Claude, tick mirrors its transcripts to the
// host: Happier resumes a session by looking for its transcript in the host's config dir.
// A stdin that is not a file is copied; when it ends, the agent gets a few seconds to
// exit by itself (cursor-agent acp keeps running after its input ends) and is then stopped.
func runAgent(bin string, argv []string, stdin io.Reader, stdout io.Writer, tick func()) error {
	if tick == nil {
		tick = func() {}
	}
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Stdout, cmd.Stderr = stdout, os.Stderr
	if stdout == nil {
		cmd.Stdout = os.Stdout
	}
	inputEnded := make(chan struct{})
	if f, ok := stdin.(*os.File); ok {
		cmd.Stdin = f
	} else {
		// Through a pipe of our own: Wait would otherwise wait for the copy, which only
		// ends when the calling program closes stdin, even after the agent has exited.
		w, err := cmd.StdinPipe()
		if err != nil {
			return err
		}
		go func() { io.Copy(w, stdin); w.Close(); close(inputEnded) }()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var stopAfter <-chan time.Time
	stopping := false
	for {
		select {
		case <-inputEnded:
			inputEnded = nil
			stopAfter = time.After(5 * time.Second)
		case <-stopAfter:
			if stopping {
				cmd.Process.Kill()
				stopAfter = nil
				continue
			}
			cmd.Process.Signal(syscall.SIGTERM)
			stopping, stopAfter = true, time.After(5*time.Second)
		case sig := <-sigs:
			cmd.Process.Signal(sig)
		case <-ticker.C:
			tick()
		case err := <-done:
			tick()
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

// agentSettings turns a --settings value into inline JSON for the sandbox, where a file of the
// host is not there (Happier passes one per session). Hooks are left out: they would run commands
// of the host inside the sandbox. Inline JSON is passed on as it is.
func agentSettings(value string) (string, []string, error) {
	if strings.HasPrefix(strings.TrimSpace(value), "{") {
		return value, nil, nil
	}
	data, err := os.ReadFile(value)
	if err != nil {
		return "", nil, fmt.Errorf("--settings %s: %w", value, err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return "", nil, fmt.Errorf("--settings %s: %w", value, err)
	}
	var notes []string
	if _, ok := m["hooks"]; ok {
		delete(m, "hooks")
		notes = append(notes, "left out the hooks of "+value+": they would run commands of the host")
	}
	out, err := json.Marshal(m)
	return string(out), notes, err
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
		case "--settings":
			if !hasValue {
				if i+1 >= len(args) {
					return nil, nil, errors.New("--settings needs a value")
				}
				i++
				value = args[i]
			}
			inline, n, err := agentSettings(value)
			if err != nil {
				return nil, nil, err
			}
			notes = append(notes, n...)
			out = append(out, "--settings", inline)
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

func needsRecreate(sb, project, agent string) error {
	return fmt.Errorf("%s was created before Keel supported %s and has no %s CLI. Keel creates it again by itself once no session runs in it; to do it now, run keel start --recreate in %s (it ends the sessions running there)", sb, agent, agent, project)
}

// acpErrorAgent speaks just enough ACP for a client to open a session, and answers every
// prompt with the error, so the client shows why the agent could not start.
func acpErrorAgent(in io.Reader, out io.Writer, cause error) error {
	r := bufio.NewReaderSize(in, 1<<20)
	w := &lineWriter{w: out}
	send := func(m map[string]any) {
		m["jsonrpc"] = "2.0"
		b, _ := json.Marshal(m)
		w.Line(b)
	}
	text := "Keel could not start the agent in the sandbox:\n\n" + cause.Error()
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					ProtocolVersion any    `json:"protocolVersion"`
					SessionID       string `json:"sessionId"`
				} `json:"params"`
			}
			if json.Unmarshal(line, &m) == nil && len(m.ID) > 0 && m.Method != "" {
				switch m.Method {
				case "initialize":
					v := m.Params.ProtocolVersion
					if v == nil {
						v = 1
					}
					// What cursor-agent itself answers: clients check for its login method.
					send(map[string]any{"id": m.ID, "result": map[string]any{
						"protocolVersion": v,
						"authMethods":     []any{map[string]any{"id": "cursor_login", "name": "Cursor login", "description": nil}},
						"agentCapabilities": map[string]any{
							"loadSession":         true,
							"mcpCapabilities":     map[string]any{"http": true, "sse": true},
							"promptCapabilities":  map[string]any{"audio": false, "embeddedContext": false, "image": true},
							"sessionCapabilities": map[string]any{"list": map[string]any{}},
						},
					}})
				case "authenticate", "session/load", "session/cancel":
					send(map[string]any{"id": m.ID, "result": map[string]any{}})
				case "session/new":
					send(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": "keel-error"}})
				case "session/prompt":
					sid := m.Params.SessionID
					if sid == "" {
						sid = "keel-error"
					}
					send(map[string]any{"method": "session/update", "params": map[string]any{
						"sessionId": sid,
						"update": map[string]any{"sessionUpdate": "agent_message_chunk",
							"content": map[string]any{"type": "text", "text": text}},
					}})
					send(map[string]any{"id": m.ID, "result": map[string]any{"stopReason": "end_turn"}})
				default:
					// Clients probe settings (modes, models) before the first prompt; an
					// error there can end the session before the reason is shown.
					send(map[string]any{"id": m.ID, "result": map[string]any{}})
				}
			}
		}
		if err != nil {
			return cause
		}
	}
}

// ---- Codex ----

func agentCodex(args []string) error {
	bin, err := codexBinary()
	if err != nil {
		return err
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-V") {
		// Happier asks for the version first; the mounted binary is the host's, so ask it here.
		return syscall.Exec(bin, []string{bin, args[0]}, os.Environ())
	}
	project, err := agentProject()
	if err != nil {
		return err
	}
	tokens, err := codexLogin()
	if err != nil {
		return err
	}
	sb, err := ensureSandbox(project, agentProfile(), false)
	if err != nil {
		return err
	}
	fail := func(err error) error { unlockSandbox(); return err }
	reg, err := loadRegistry()
	if err != nil {
		return fail(err)
	}
	if !sandboxHasMount(reg.Sandboxes[sb], codexReleasesDir()) {
		return fail(needsRecreate(sb, project, "Codex"))
	}
	if err := useCodexLogin(sb, tokens); err != nil {
		return fail(err)
	}
	codexHome := filepath.Join(homesRoot(), sb, "codex")
	if err := codexSandboxHome(codexHome, tokens); err != nil {
		return fail(err)
	}
	route, err := mcpRouter(sb)
	if err != nil {
		return fail(err)
	}
	codexArgs, notes, err := codexAgentArgs(args, route)
	if err != nil {
		return fail(err)
	}
	for _, n := range notes {
		prog.Log("%s", n)
	}
	hostSock, inner := "", ""
	if i := listenArg(codexArgs); i >= 0 && len(codexArgs) > 0 && codexArgs[0] == "app-server" {
		if p, ok := strings.CutPrefix(codexArgs[i], "unix://"); ok {
			if p == "" {
				return fail(errors.New("codex app-server --listen unix:// without a path is not supported in a sandbox"))
			}
			b := make([]byte, 8)
			rand.Read(b)
			hostSock, inner = p, "/tmp/keel-codex-"+hex.EncodeToString(b)+".sock"
			codexArgs[i] = "unix://" + inner
		}
	}
	agentLog(project, "codex", args, codexArgs)
	// SQLite would put its temporary files in /var/tmp, which Landlock does not let it
	// open (its access check passes all the same), and Codex's state database fails.
	env := []string{"CODEX_HOME=" + codexHome, "SQLITE_TMPDIR=/tmp"}
	script := codexStartScript
	if hostSock != "" {
		script = codexServeScript
	}
	shell, argv, err := execArgv(sb, project, nil, env,
		append([]string{"sh", "-c", script, "keel-codex", bin}, codexArgs...))
	if err != nil {
		return err
	}
	if hostSock != "" {
		return bridgeAppServer(shell, argv, sb, project, codexHome, bin, inner, hostSock)
	}
	if isTerminal(os.Stdin) {
		return syscall.Exec(shell, argv, os.Environ())
	}
	return runAgent(shell, argv, os.Stdin, nil, nil)
}

// codexBinary finds the host's Codex, which must be a standalone release in
// ~/.codex/packages/standalone/releases: that folder is what the sandbox mounts.
func codexBinary() (string, error) {
	if p, err := exec.LookPath("codex"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil && inside(real, codexReleasesDir()) {
			return real, nil
		}
	}
	entries, _ := os.ReadDir(codexReleasesDir())
	for i := len(entries) - 1; i >= 0; i-- {
		p := filepath.Join(codexReleasesDir(), entries[i].Name(), "bin", "codex")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no standalone Codex release in %s (Keel runs only that install of Codex in sandboxes)", tilde(codexReleasesDir()))
}

// listenArg returns the index of the value of --listen, or -1.
func listenArg(args []string) int {
	for i, a := range args {
		if a == "--listen" && i+1 < len(args) {
			return i + 1
		}
	}
	return -1
}

var tomlEnvURL = regexp.MustCompile(`HAPPIER_HTTP_MCP_URL\s*=\s*"([^"]*)"`)

// codexAgentArgs rewrites Codex's -c mcp_servers.<name>.* overrides like agentArgs does for
// Claude: Happier's server becomes an HTTP server reached through the broker, with the
// sandbox's token from KEEL_HOST_TOKEN; other servers are left out.
func codexAgentArgs(args []string, route func(string) (string, error)) (out, notes []string, err error) {
	type server struct {
		fields map[string]string
		order  []string
	}
	servers := map[string]*server{}
	var names []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		var kv string
		switch {
		case a == "-c" || a == "--config":
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("%s needs a value", a)
			}
			i++
			kv = args[i]
		case strings.HasPrefix(a, "--config="):
			kv = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-c") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			kv = strings.TrimPrefix(strings.TrimPrefix(a, "-c"), "=")
		default:
			out = append(out, a)
			continue
		}
		key, value, _ := strings.Cut(kv, "=")
		rest, ok := strings.CutPrefix(strings.TrimSpace(key), "mcp_servers.")
		if !ok {
			out = append(out, "-c", kv)
			continue
		}
		name, field, _ := strings.Cut(rest, ".")
		s := servers[name]
		if s == nil {
			s = &server{fields: map[string]string{}}
			servers[name] = s
			names = append(names, name)
		}
		s.fields[field] = value
		s.order = append(s.order, field)
	}
	for _, name := range names {
		s := servers[name]
		var target string
		json.Unmarshal([]byte(s.fields["url"]), &target)
		var sargs []string
		if json.Unmarshal([]byte(s.fields["args"]), &sargs) == nil {
			for j, a := range sargs {
				if a == "--url" && j+1 < len(sargs) {
					target = sargs[j+1]
				}
			}
		}
		if m := tomlEnvURL.FindStringSubmatch(s.fields["env"]); m != nil && target == "" {
			target = m[1]
		}
		happier := strings.HasPrefix(name, "happier") || strings.HasPrefix(name, "happy")
		if !happier || !happierBridgeURL.MatchString(target) {
			notes = append(notes, fmt.Sprintf("left out MCP server %s: it would run on the host", name))
			continue
		}
		u, err := route(target)
		if err != nil {
			return nil, nil, err
		}
		q, _ := json.Marshal(u)
		out = append(out, "-c", "mcp_servers."+name+".url="+string(q),
			"-c", "mcp_servers."+name+`.bearer_token_env_var="KEEL_HOST_TOKEN"`)
		for _, f := range s.order {
			switch f {
			case "command", "args", "env", "cwd", "url", "env_vars", "bearer_token_env_var", "http_headers", "env_http_headers":
				continue
			}
			out = append(out, "-c", "mcp_servers."+name+"."+f+"="+s.fields[f])
		}
	}
	return out, notes, nil
}

// bridgeAppServer runs Codex's app-server in the sandbox on a socket there, and serves the
// socket the calling program asked for on the host: each connection goes through
// "codex app-server proxy", which passes the bytes on to the socket in the sandbox.
func bridgeAppServer(shell string, argv []string, sb, project, codexHome, bin, inner, hostSock string) error {
	server := exec.Command(shell, argv[1:]...)
	server.Stdout, server.Stderr = os.Stderr, os.Stderr
	// Held open while keel runs: when keel ends, even killed, the server's input ends and
	// codexServeScript stops the app-server in the sandbox.
	keepAlive, err := server.StdinPipe()
	if err != nil {
		return err
	}
	defer keepAlive.Close()
	if err := server.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Wait() }()
	var mu sync.Mutex
	var proxies []*exec.Cmd
	stopAll := func() {
		server.Process.Signal(syscall.SIGTERM)
		mu.Lock()
		for _, p := range proxies {
			if p.Process != nil {
				p.Process.Signal(syscall.SIGTERM)
			}
		}
		mu.Unlock()
		os.Remove(hostSock)
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	// The calling program waits for the socket to appear, so create it once the one in the
	// sandbox is there.
	ready := false
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); {
		select {
		case err := <-done:
			return fmt.Errorf("codex app-server ended before it was ready: %v", err)
		case <-sigs:
			stopAll()
			return errors.New("stopped")
		default:
		}
		if exec.Command(shell, "sandbox", "exec", "--name", sb, "--", "test", "-S", inner).Run() == nil {
			ready = true
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !ready {
		stopAll()
		return errors.New("codex app-server in the sandbox did not open its socket")
	}
	os.MkdirAll(filepath.Dir(hostSock), 0o700)
	os.Remove(hostSock)
	ln, err := net.Listen("unix", hostSock)
	if err != nil {
		stopAll()
		return err
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			p := exec.Command(shell, "sandbox", "exec", "--name", sb, "--workdir", project,
				"--env", "CODEX_HOME="+codexHome, "--env", "SQLITE_TMPDIR=/tmp", "--", bin, "app-server", "proxy", "--sock", inner)
			p.Stdin, p.Stdout, p.Stderr = conn, conn, os.Stderr
			mu.Lock()
			proxies = append(proxies, p)
			mu.Unlock()
			go func() {
				if err := p.Run(); err != nil {
					prog.Log("codex app-server proxy: %v", err)
				}
				conn.Close()
			}()
		}
	}()
	for {
		select {
		case sig := <-sigs:
			stopAll()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				server.Process.Kill()
			}
			if sig == syscall.SIGINT {
				os.Exit(130)
			}
			os.Exit(143)
		case err := <-done:
			stopAll()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				os.Exit(ee.ExitCode())
			}
			return err
		}
	}
}
