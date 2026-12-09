package checks

import (
	"encoding/json"
	"os"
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
	opt := Options{StateDir: t.TempDir()}

	if out, err := Decide(event(dir, good, "s"), opt); err != nil || out != "" {
		t.Errorf("a passing file must give no output (a missing tool is skipped): %q %v", out, err)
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

func TestTimeoutIsSkippedNotBlocked(t *testing.T) {
	dir := project(t, `{"checks":[{"id":"slow","files":["*.txt"],"run":["sleep","30"],"timeout":1}]}`)
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0o644)
	out, err := Decide(event(dir, f, "s"), Options{})
	if err != nil || out != "" {
		t.Errorf("a timeout must not block: %q %v", out, err)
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
