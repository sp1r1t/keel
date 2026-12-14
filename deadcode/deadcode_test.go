package deadcode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"keel/gittest"
)

const gomod = "module example.com/m\n\ngo 1.21\n"

func needGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
}

func names(fs []Func) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Name)
	}
	return strings.Join(s, ",")
}

// A function whose last caller the change removed is new dead code, in a file the change did not touch.
func TestNewFindsFunctionLeftWithoutCaller(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{
		"go.mod":     gomod,
		"main.go":    "package main\n\nfunc main() { helper(); old() }\n",
		"helper.go":  "package main\n\nfunc helper() {}\n",
		"already.go": "package main\n\nfunc old() {}\n\nfunc unused() {}\n",
	}, map[string]string{
		"main.go": "package main\n\nfunc main() { old() }\n",
	})
	dead, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(dead); got != "helper" {
		t.Fatalf("new dead functions = %q, want helper (unused was dead before)", got)
	}
	if dead[0].File != "helper.go" || dead[0].Line != 3 {
		t.Fatalf("position = %s:%d, want helper.go:3", dead[0].File, dead[0].Line)
	}
	all, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(all); got != "unused,helper" {
		t.Fatalf("all dead functions = %q, want unused,helper", got)
	}
}

// A function only a test calls is alive: the test is its caller.
func TestTestIsACaller(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{
			"util.go":      "package main\n\nfunc double(x int) int { return 2 * x }\n",
			"util_test.go": "package main\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif double(2) != 4 {\n\t\tt.Fatal()\n\t}\n}\n",
		})
	dead, err := New(dir)
	if err != nil || len(dead) != 0 {
		t.Fatalf("dead = %v, %v; want none", dead, err)
	}
}

// Code that does not build is a finding the agent can fix, not a check that could not run.
func TestBrokenBuildIsAFinding(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{"main.go": "package main\n\nfunc main() { missing() }\n"})
	var b strings.Builder
	if code := Main(dir, []string{"main.go"}, &b); code != ExitFindings {
		t.Fatalf("exit %d, want %d: %s", code, ExitFindings, b.String())
	}
	if !strings.Contains(b.String(), "does not build") {
		t.Fatalf("output %q does not say the code does not build", b.String())
	}
}

func TestMain(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{"extra.go": "package main\n\nfunc later() {}\n"})
	var b strings.Builder
	if code := Main(dir, []string{"extra.go"}, &b); code != ExitFindings {
		t.Fatalf("exit %d, want %d: %s", code, ExitFindings, b.String())
	}
	if !strings.Contains(b.String(), "extra.go:3: later is never called") || !strings.Contains(b.String(), "How to fix") {
		t.Fatalf("output %q lacks the finding or the hint", b.String())
	}
	b.Reset()
	if code := Main(dir, []string{"README.md"}, &b); code != 0 {
		t.Fatalf("without Go files: exit %d, want 0: %s", code, b.String())
	}
	os.Remove(filepath.Join(dir, "go.mod"))
	if code := Main(dir, []string{"extra.go"}, &b); code != ExitUnavailable {
		t.Fatalf("without go.mod: exit %d, want %d", code, ExitUnavailable)
	}
}

// In a sandbox .git is read-only: comparing with HEAD must not write to it.
func TestReadOnlyGit(t *testing.T) {
	needGo(t)
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() { a() }\n\nfunc a() {}\n"},
		map[string]string{"main.go": "package main\n\nfunc main() {}\n\nfunc a() {}\n"})
	git := filepath.Join(dir, ".git")
	filepath.Walk(git, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			os.Chmod(p, info.Mode()&^0o222)
		}
		return nil
	})
	t.Cleanup(func() {
		filepath.Walk(git, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				os.Chmod(p, info.Mode()|0o200)
			}
			return nil
		})
	})
	dead, err := New(dir)
	if err != nil || names(dead) != "a" {
		t.Fatalf("dead = %v, %v; want a", dead, err)
	}
}
