package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanFiles(t *testing.T) {
	r := &planRun{files: map[string][]string{"1.1": {"b.go", "a.go"}, "1.2": {"a.go", "c.go"}, "2.1": {"d.go"}}}
	got := strings.Join(r.planFiles(map[string]bool{"2.1": true}), " ")
	if got != "a.go b.go c.go" {
		t.Fatalf("the files of the steps still to do, once each: %q", got)
	}
}

func TestAllowances(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(dir, "old.go"), []byte("// keel:allow-complexity already there\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	base := git("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "new.go"), []byte("package a\n\n// keel:allow-complexity a table of rules\nfunc rules() {}\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "run")
	r := &planRun{worktree: dir, base: base}
	got := r.allowances()
	if len(got) != 1 || got[0] != "new.go: a table of rules" {
		t.Fatalf("only the run's own exceptions: %q", got)
	}
}
