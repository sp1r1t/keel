package checks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, rel string
		want         bool
	}{
		{"*.go", "main.go", true},
		{"*.go", "a/b/main.go", true}, // no slash: the file name anywhere
		{"*.go", "main.js", false},
		{"src/**/*.js", "src/a.js", true},
		{"src/**/*.js", "src/x/y/a.js", true},
		{"src/**/*.js", "lib/a.js", false},
		{"src/**", "src/x/y.txt", true},
		{"**/*.test.js", "tests/a.test.js", true},
		{"**/*.test.js", "a.test.js", true},
		{"docs/*.md", "docs/a.md", true},
		{"docs/*.md", "docs/x/a.md", false},
		{"**/vendor/**", "a/vendor/b/c.go", true},
	} {
		if got := Match(c.pattern, c.rel); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.rel, got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	ok := `{"checks":[{"id":"a","files":["*.go"],"run":["gofmt","-l","{file}"],"fail_on_output":true}]}`
	if f, err := Parse("x", []byte(ok)); err != nil || len(f.Checks) != 1 {
		t.Fatalf("valid file: %v", err)
	}
	for name, body := range map[string]string{
		"not json":     `{`,
		"unknown":      `{"check":[]}`,
		"no id":        `{"checks":[{"files":["*"],"run":["x"]}]}`,
		"no files":     `{"checks":[{"id":"a","run":["x"]}]}`,
		"no run":       `{"checks":[{"id":"a","files":["*"]}]}`,
		"duplicate id": `{"checks":[{"id":"a","files":["*"],"run":["x"]},{"id":"a","files":["*"],"run":["x"]}]}`,
		"timeout":      `{"checks":[{"id":"a","files":["*"],"run":["x"],"timeout":9999}]}`,
		"when":         `{"checks":[{"id":"a","files":["*"],"run":["x"],"when":"later"}]}`,
		"gate format":  `{"checks":[{"id":"a","files":["*"],"run":["x"],"when":"gate","format":true}]}`,
	} {
		if _, err := Parse("x", []byte(body)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func project(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".keel"), 0o755)
	os.WriteFile(filepath.Join(dir, ProjectFile), []byte(body), 0o644)
	return dir
}

func event(dir, file, session string) []byte {
	b, _ := json.Marshal(map[string]any{"session_id": session, "cwd": dir, "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": file}})
	return b
}

func TestDecide(t *testing.T) {
	// "grep -q TODO {file}" fails when it finds nothing; use test -s style checks that need no extra tools.
	dir := project(t, `{"checks":[
	  {"id":"nonempty","files":["*.txt"],"run":["test","-s","{file}"]},
	  {"id":"nofoo","files":["*.txt"],"run":["grep","-n","foo","{file}"],"fail_on_output":true},
	  {"id":"gone","files":["*.txt"],"run":["definitely-not-installed-xyz","{file}"]}
	]}`)
	good := filepath.Join(dir, "good.txt")
	os.WriteFile(good, []byte("fine\n"), 0o644)
	bad := filepath.Join(dir, "bad.txt")
	os.WriteFile(bad, []byte("has foo here\n"), 0o644)
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(empty, nil, 0o644)
	opt := Options{StateDir: t.TempDir(), Quiet: true}

	if out, err := Decide(event(dir, good, "s"), opt); err != nil || out != "" {
		t.Errorf("a passing file must give a run's agent no output (a missing tool is the gate's): %q %v", out, err)
	}
	out, _ := Decide(event(dir, bad, "s"), opt)
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, "nofoo") || !strings.Contains(out, "has foo here") || !strings.Contains(out, "grep -n foo bad.txt") {
		t.Errorf("a failing check must block with its output and command: %s", out)
	}
	out, _ = Decide(event(dir, empty, "s"), opt)
	if !strings.Contains(out, "nonempty") {
		t.Errorf("exit status failure: %s", out)
	}
	// Other files, tools and places are ignored.
	other := filepath.Join(dir, "x.go")
	os.WriteFile(other, []byte("package x\n"), 0o644)
	if out, _ := Decide(event(dir, other, "s"), opt); out != "" {
		t.Errorf("no check applies to a .go file: %s", out)
	}
	if out, _ := Decide(event(dir, "/etc/hostname", "s"), opt); out != "" {
		t.Errorf("a file outside the project must be ignored: %s", out)
	}
	if out, _ := Decide(event(dir, filepath.Join(dir, "node_modules", "p", "a.txt"), "s"), opt); out != "" {
		t.Errorf("node_modules must be ignored: %s", out)
	}
	notEdit, _ := json.Marshal(map[string]any{"cwd": dir, "tool_name": "Bash", "tool_input": map[string]any{"file_path": bad}})
	if out, _ := Decide(notEdit, opt); out != "" {
		t.Errorf("only edit tools are checked: %s", out)
	}
}

func TestFixRunsFirst(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"fixer","files":["*.txt"],"fix":["cp","{file}.good","{file}"],"run":["grep","-q","good","{file}"]}]}`)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("bad\n"), 0o644)
	os.WriteFile(f+".good", []byte("good\n"), 0o644)
	// grep -q good passes only when the fix step ran first.
	out, _ := Decide(event(dir, f, "s"), Options{})
	if out != "" {
		t.Errorf("unexpected block: %s", out)
	}
	if b, _ := os.ReadFile(f); string(b) != "good\n" {
		t.Errorf("the fix step did not run: %q", b)
	}
}

func TestTimeoutIsUncheckedNotBlocked(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"slow","files":["*.txt"],"run":["sleep","30"],"timeout":1}]}`)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	if o := RunCheck(dir, "a.txt", Check{ID: "slow", Run: []string{"sleep", "30"}, Timeout: 1}); o.Unchecked == "" || o.Failed {
		t.Errorf("a timeout is unchecked: %+v", o)
	}
	out, err := Decide(event(dir, f, "s"), Options{Quiet: true})
	if err != nil || out != "" {
		t.Errorf("a timeout must not block a run's agent: %q %v", out, err)
	}
}

func TestUncheckedIsToldOnceAndNeverBlocks(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"gone","files":["*.txt"],"run":["definitely-not-installed-xyz","{file}"]},
	  {"id":"says","files":["*.txt"],"run":["sh","-c","echo tool missing; exit 125"]}]}`)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	opt := Options{StateDir: t.TempDir()}
	out, _ := Decide(event(dir, f, "s"), opt)
	if strings.Contains(out, `"decision"`) || !strings.Contains(out, "additionalContext") || !strings.Contains(out, `\"gone\"`) ||
		!strings.Contains(out, "tool missing") || !strings.Contains(out, "does not mean the file passed") {
		t.Errorf("an interactive agent is told, without a block: %s", out)
	}
	if out, _ := Decide(event(dir, f, "s"), opt); out != "" {
		t.Errorf("only once per session: %s", out)
	}
}

func TestRunFiles(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"nofoo","files":["*.txt"],"run":["grep","-n","foo","{file}"],"fail_on_output":true},
	  {"id":"md","files":["*.md"],"run":["sh","-c","exit 125"]}]}`)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("foo\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("ok\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "c.md"), []byte("x\n"), 0o644)
	sets, root, err := Sets(dir, "")
	if err != nil || root != dir {
		t.Fatal(root, err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	os.Remove(filepath.Join(dir, "a.txt"))
	if out, code := RunFiles(root, []string{"b.txt", "a.txt"}, sets); code != 0 || out != "" {
		t.Errorf("passing and deleted files: %d %q", code, out)
	}
	if out, code := RunFiles(root, []string{"rc/app.txt"}, sets); code != ExitUnchecked || !strings.Contains(out, "rc/app.txt: not found") {
		t.Errorf("a file that never existed is unchecked, not passed: %d %q", code, out)
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("foo\n"), 0o644)
	if out, code := RunFiles(root, []string{"c.md"}, sets); code != ExitUnchecked || !strings.Contains(out, "unchecked, not passed") {
		t.Errorf("a check that could not run is unchecked: %d %q", code, out)
	}
	if out, code := RunFiles(root, []string{"a.txt", "c.md"}, sets); code != 1 || !strings.Contains(out, "nofoo") || !strings.Contains(out, "unchecked") {
		t.Errorf("a failure comes first and the unchecked are still listed: %d %q", code, out)
	}
}

// A check with "when": "gate" runs once at the gate, on all the files it applies to, and never after an edit.
func TestGateCheck(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"all","files":["*.txt"],"when":"gate","run":["sh","-c","echo \"$@\" >> calls; exit 1","sh","{files}"]}]}`)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b\n"), 0o644)
	sets, root, err := Sets(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Decide(event(dir, filepath.Join(dir, "a.txt"), "s"), Options{StateDir: t.TempDir()}); err != nil || out != "" {
		t.Fatalf("after an edit a gate check does not run: %q %v", out, err)
	}
	out, code := RunFiles(root, []string{"a.txt", "b.txt", "c.md"}, sets)
	if code != 1 || !strings.Contains(out, `Check "all" failed on the changed files`) {
		t.Fatalf("gate: %d %q", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if string(calls) != "a.txt b.txt\n" {
		t.Fatalf("the check ran with %q, want once with a.txt b.txt", calls)
	}
}

func TestPreflight(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"gone","files":["*.txt"],"run":["definitely-not-installed-xyz","{file}"]},
	  {"id":"local","files":["*.js"],"run":["node_modules/.bin/eslint","{file}"]},
	  {"id":"fine","files":["*.txt"],"run":["grep","x","{file}"]},
	  {"id":"own","files":["*.go"],"run":["host","complexity","{file}"]},
	  {"id":"fmt","files":["*.js","*.go"],"run":["true"],"format":true}]}`)
	sets, root, _ := Sets(dir, "")
	if p := Preflight(root, []string{"docs/a.md"}, sets); len(p) != 0 {
		t.Errorf("no check applies: %v", p)
	}
	p := Preflight(root, []string{"a.txt", "new/b.txt", "x.js"}, sets)
	if len(p) != 2 || !strings.Contains(p[0], "definitely-not-installed-xyz is not installed") || !strings.Contains(p[0], "2 files") ||
		!strings.Contains(p[1], "node_modules/.bin/eslint is not installed in the factory worktree") {
		t.Errorf("got %q", p)
	}
	defer func() { Doctor = nil }()
	Doctor = func(argv, exts []string) ([]string, bool) {
		if argv[0] != "host" {
			return nil, false
		}
		return []string{"needs a tool for " + strings.Join(exts, " ")}, true
	}
	if p := Preflight(root, []string{"a.go"}, sets); len(p) != 1 || !strings.Contains(p[0], "needs a tool for .go") {
		t.Errorf("Keel's own checks ask Doctor: %q", p)
	}
}

func TestRepeatedFailureStopsTheLoop(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"nofoo","files":["*.txt"],"run":["grep","-n","foo","{file}"],"fail_on_output":true}]}`)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("foo\n"), 0o644)
	opt := Options{StateDir: t.TempDir()}
	for i := 1; i < RepeatLimit; i++ {
		if out, _ := Decide(event(dir, f, "s1"), opt); !strings.Contains(out, "Fix this before you continue") {
			t.Fatalf("failure %d: %s", i, out)
		}
	}
	out, _ := Decide(event(dir, f, "s1"), opt)
	if !strings.Contains(out, "same output 3 times") || !strings.Contains(out, "Stop retrying") {
		t.Errorf("the third identical failure must say stop: %s", out)
	}
	// A different session starts counting again, and a pass resets the count.
	if out, _ := Decide(event(dir, f, "s2"), opt); strings.Contains(out, "Stop retrying") {
		t.Errorf("another session must start at one: %s", out)
	}
	os.WriteFile(f, []byte("ok\n"), 0o644)
	Decide(event(dir, f, "s1"), opt)
	os.WriteFile(f, []byte("foo\n"), 0o644)
	if out, _ := Decide(event(dir, f, "s1"), opt); strings.Contains(out, "Stop retrying") {
		t.Errorf("a pass must reset the count: %s", out)
	}
}

func TestSharedChecksAndProjectOrder(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"p","files":["*.txt"],"run":["grep","-n","foo","{file}"],"fail_on_output":true}]}`)
	shared := filepath.Join(t.TempDir(), "checks.json")
	os.WriteFile(shared, []byte(`{"checks":[{"id":"g","files":["*.txt"],"run":["grep","-n","foo","{file}"],"fail_on_output":true}]}`), 0o644)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("foo\n"), 0o644)
	out, _ := Decide(event(dir, f, "s"), Options{SharedFile: shared})
	ip, ig := strings.Index(out, `\"p\"`), strings.Index(out, `\"g\"`)
	if ip < 0 || ig < 0 || ip > ig {
		t.Errorf("both sets must report, the project's first: %s", out)
	}
}

func TestTrim(t *testing.T) {
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, "line")
	}
	got := Trim(strings.Join(lines, "\n"))
	if !strings.Contains(got, "(60 more lines)") || strings.Count(got, "line\n") > 40 {
		t.Errorf("lines not cut: %q", got)
	}
	long := strings.Repeat("x", 5000)
	if got := Trim(long); len(got) > maxBytes+40 {
		t.Errorf("bytes not cut: %d", len(got))
	}
	if got := Trim("short\n"); got != "short" {
		t.Errorf("short output changed: %q", got)
	}
}

// Every code file needs a formatter: a run whose plan writes one without it does not start.
func TestUnformattedCodeFilesStopThePreflight(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"lint","files":["*.js"],"run":["true"]},
	  {"id":"prettier","files":["src/**/*.js"],"run":["true"],"format":true}]}`)
	sets, root, _ := Sets(dir, "")
	p := Preflight(root, []string{"src/app.js", "tools/x.js", "tools/y.js", "main.go", "README.md"}, sets)
	if len(p) != 2 || !strings.Contains(p[0], "no formatter for .go files (1, for example main.go)") ||
		!strings.Contains(p[1], "no formatter for .js files (2, for example tools/x.js)") {
		t.Errorf("got %q", p)
	}
	if got := Ordered(sets); got[0].ID != "prettier" || got[1].ID != "lint" {
		t.Errorf("formatters run first: %v", got)
	}
}
