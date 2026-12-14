// host runs an allowlisted command on the host through the Keel broker.
// It is the only program in a sandbox that the network policy lets reach the broker.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"keel/boundary"
	"keel/checks"
	"keel/complexity"
	"keel/deadcode"
	"keel/duplication"
)

const help = `host: run a command on the host through the Keel broker

Usage:
  host [--tail N] <tool> <args>...
  host --hook          Claude Code hook (stdin JSON): budget and command checks on the host, quality checks here
  host check [--preflight] <file>...
                       run the project's quality checks on files here: exit 0 passed, 1 failed,
                       125 a check could not run. --preflight: only say what is missing for them
  host complexity ...  the code health check (host complexity --help)
  host duplication ... new copies of code (host duplication --help)
  host deadcode ...    Go functions a change left unused (host deadcode --help)

The broker runs the command in the current folder, on the host, if this
sandbox's profile allows it. Full output goes to a log file in the project
(path printed at the end); here you get the last lines (default 40) and the
command's exit code.

Examples:
  host gradle :app:assembleDebug
  host device claim emulator
  host adb -s emulator-5554 shell getprop ro.build.version.sdk
  host device install emulator-5554 app/build/outputs/apk/debug/app-debug.apk
  host nmap -sT -p 22,80,443 10.37.0.0/28
  host serve start     forward a host port here; prints the port to serve on and the link
  host serve list      show this sandbox's forward
  host serve stop      end it

Environment:
  KEEL_HOST_URL         broker address (default http://host.openshell.internal:7777)
  KEEL_HOST_TOKEN       this sandbox's token, or
  KEEL_HOST_TOKEN_FILE  file holding it (default ~/.keel/host-token)
  KEEL_ROLE             worker, gate or check: the role rules of the regulator apply
  KEEL_ALLOWED_FILES    files this agent may edit (newline or comma separated; empty: any)
  KEEL_BOUNDARY_ROOT    folder those paths are relative to (default: the session's folder)

Exit codes: the command's own; 126 when the broker refuses the command;
125 when the broker cannot be reached.
`

type event struct {
	Event   string `json:"event"`
	Log     string `json:"log"`
	Code    int    `json:"code"`
	Tail    string `json:"tail"`
	Message string `json:"message"`
	Elapsed int    `json:"elapsed"`
}

func fail(code int, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "host: "+format+"\n", a...)
	os.Exit(code)
}

func token() string {
	if t := os.Getenv("KEEL_HOST_TOKEN"); t != "" {
		return t
	}
	f := os.Getenv("KEEL_HOST_TOKEN_FILE")
	if f == "" {
		h, _ := os.UserHomeDir()
		f = filepath.Join(h, ".keel", "host-token")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		fail(125, "no token: set KEEL_HOST_TOKEN or put it in %s", f)
	}
	return strings.TrimSpace(string(b))
}

// hook forwards a Claude Code hook event (stdin) to the broker's budget check and
// prints its answer. Any failure allows the tool call (exit 0, message on stderr).
func hook() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return
	}
	var ev struct {
		Event string `json:"hook_event_name"`
	}
	if json.Unmarshal(data, &ev) == nil && ev.Event == "PostToolUse" {
		// Quality checks run here, in the sandbox, on the file just edited. They need no broker.
		quiet := os.Getenv("KEEL_ROLE") != "" // an agent of a run: the gate checks again
		out, err := checks.Decide(data, checks.Options{
			SharedFile: sharedChecks(),
			StateDir:   filepath.Join(os.TempDir(), "keel-checks"),
			Quiet:      quiet,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "host: quality checks could not run:", err)
			if !quiet {
				note, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse",
					"additionalContext": "Keel's quality checks could not run (" + err.Error() + "). This is not yours to fix and does not mean the file passed. Tell the user."}})
				fmt.Println(string(note))
			}
			return
		}
		fmt.Print(out)
		return
	}
	if allowed := boundary.Parse(os.Getenv("KEEL_ALLOWED_FILES")); len(allowed) > 0 {
		// An orchestrated worker may write only the files of its step.
		if out := boundary.Decide(data, allowed, os.Getenv("KEEL_BOUNDARY_ROOT")); out != "" {
			fmt.Print(out)
			return
		}
	}
	req, _ := http.NewRequest("POST", strings.TrimSuffix(brokerURL(), "/")+"/v1/hook", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+token())
	req.Header.Set("X-Keel-Account", os.Getenv("KEEL_ACCOUNT"))
	req.Header.Set("X-Keel-Role", os.Getenv("KEEL_ROLE"))
	req.Header.Set("X-Keel-Kind", os.Getenv("KEEL_KIND"))
	req.Header.Set("X-Keel-Happier", os.Getenv("KEEL_HAPPIER_SESSION"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "host: budget check skipped, broker unreachable:", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fmt.Fprintln(os.Stderr, "host: budget check skipped, broker answered", resp.Status)
		return
	}
	io.Copy(os.Stdout, resp.Body)
}

func brokerURL() string {
	if u := os.Getenv("KEEL_HOST_URL"); u != "" {
		return u
	}
	return "http://host.openshell.internal:7777"
}

func main() {
	args, tail := os.Args[1:], 0
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(help)
		if len(args) == 0 {
			os.Exit(2)
		}
		return
	}
	complexity.Register(sharedChecks())
	duplication.Register()
	deadcode.Register()
	switch args[0] {
	case "--hook":
		hook()
		return
	case "check":
		os.Exit(checkFiles(args[1:]))
	case "complexity":
		cwd, _ := os.Getwd()
		os.Exit(complexity.Main(cwd, args[1:], os.Stdout, sharedChecks()))
	case "duplication":
		cwd, _ := os.Getwd()
		os.Exit(duplication.Main(cwd, args[1:], os.Stdout))
	case "deadcode":
		cwd, _ := os.Getwd()
		os.Exit(deadcode.Main(cwd, args[1:], os.Stdout))
	}
	if args[0] == "--tail" {
		if len(args) < 3 {
			fail(2, "usage: host [--tail N] <tool> <args>...")
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 {
			fail(2, "--tail needs a positive number")
		}
		tail, args = n, args[2:]
	}
	cwd, err := os.Getwd()
	if err != nil {
		fail(125, "%v", err)
	}
	url := brokerURL()
	body, _ := json.Marshal(map[string]any{"argv": args, "cwd": cwd, "tail": tail})
	req, _ := http.NewRequest("POST", strings.TrimSuffix(url, "/")+"/v1/run", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fail(125, "cannot reach the broker at %s: %v", url, err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		switch e.Event {
		case "refused":
			fail(126, "refused: %s", e.Message)
		case "wait":
			fmt.Fprintln(os.Stderr, "host: "+e.Message)
		case "alive":
			fmt.Fprintf(os.Stderr, "host: still running (%ds)\n", e.Elapsed)
		case "error":
			fail(125, "broker error: %s", e.Message)
		case "exit":
			if e.Tail != "" {
				fmt.Println(e.Tail)
			}
			if e.Message != "" {
				fmt.Fprintln(os.Stderr, "host: "+e.Message)
			}
			fmt.Fprintf(os.Stderr, "host: exit %d, full output: %s\n", e.Code, e.Log)
			os.Exit(e.Code)
		}
	}
	fail(125, "the broker closed the connection before the command finished (HTTP %d)", resp.StatusCode)
}

func sharedChecks() string { return envOr("KEEL_CHECKS_SHARED", "/etc/claude-code/checks.json") }

// checkFiles runs the quality checks on files, for the gate of a run, or with --preflight says what is
// missing for them before the run starts.
func checkFiles(args []string) int {
	preflight := len(args) > 0 && args[0] == "--preflight"
	if preflight {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: host check [--preflight] <file>...")
		return 2
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Println(err)
		return checks.ExitUnchecked
	}
	sets, root, err := checks.Sets(cwd, sharedChecks())
	if err != nil {
		fmt.Println("the checks files cannot be read:", err)
		return checks.ExitUnchecked
	}
	var rels []string
	for _, a := range args {
		p := a
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
			rels = append(rels, rel)
		}
	}
	if preflight {
		problems := checks.Preflight(root, rels, sets)
		if len(problems) == 0 {
			return 0
		}
		fmt.Printf("Missing for the quality checks of these files:\n- %s\n", strings.Join(problems, "\n- "))
		return checks.ExitUnchecked
	}
	out, code := checks.RunFiles(root, rels, sets)
	fmt.Print(out)
	return code
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
