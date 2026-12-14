package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"keel/checks"
)

func capture(t *testing.T, f func() error) string {
	t.Helper()
	r, w, _ := os.Pipe()
	stdout := os.Stdout
	os.Stdout = w
	err := f()
	w.Close()
	os.Stdout = stdout
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1<<16)
	n, _ := r.Read(b)
	return string(b[:n])
}

func TestChecksAddListRemoveRun(t *testing.T) {
	project := isolate(t)
	os.MkdirAll(filepath.Join(project, "src"), 0o755)
	os.WriteFile(filepath.Join(project, "src", "a.txt"), []byte("hello foo\n"), 0o644)
	os.WriteFile(filepath.Join(project, "src", "b.txt"), []byte("fine\n"), 0o644)

	if err := checksAdd([]string{"nofoo", "--files", "src/**/*.txt", "--fail-on-output", "--project", project, "--", "grep", "-n", "foo", "{file}"}); err != nil {
		t.Fatal(err)
	}
	if err := checksAdd([]string{"nofoo", "--files", "*.txt", "--project", project, "--", "true"}); err == nil {
		t.Error("a duplicate id must fail")
	}
	if err := checksAdd([]string{"bad", "--files", "*", "--timeout", "9999", "--project", project, "--", "true"}); err == nil {
		t.Error("an invalid timeout must fail")
	}
	out := capture(t, func() error { return checksList([]string{"--project", project}) })
	if !strings.Contains(out, "nofoo [project]") || !strings.Contains(out, "grep -n foo {file}") {
		t.Errorf("list: %s", out)
	}
	out = capture(t, func() error { return checksRun([]string{filepath.Join(project, "src", "a.txt"), "--project", project}) })
	if !strings.Contains(out, "FAILED   nofoo") || !strings.Contains(out, "hello foo") {
		t.Errorf("run on a failing file: %s", out)
	}
	out = capture(t, func() error { return checksRun([]string{filepath.Join(project, "src", "b.txt"), "--project", project}) })
	if !strings.Contains(out, "passed   nofoo") {
		t.Errorf("run on a passing file: %s", out)
	}
	out = capture(t, func() error { return checksRun([]string{filepath.Join(project, "other.md"), "--project", project}) })
	if !strings.Contains(out, "no check applies") {
		t.Errorf("run with no match: %s", out)
	}
	if err := checksRemove([]string{"nofoo", "--project", project}); err != nil {
		t.Fatal(err)
	}
	if checksRemove([]string{"nofoo", "--project", project}) == nil {
		t.Error("removing a missing check must fail")
	}
}

func TestGlobalChecksAreMirroredToTheSharedHome(t *testing.T) {
	isolate(t)
	if err := os.MkdirAll(sharedHome(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checksAdd([]string{"gofmt", "--files", "**/*.go", "--fail-on-output", "--global", "--", "gofmt", "-l", "{file}"}); err != nil {
		t.Fatal(err)
	}
	g, err := checks.Load(sharedChecksPath())
	if err != nil || g == nil || len(g.Checks) != 1 {
		t.Fatalf("the shared copy: %+v %v", g, err)
	}
	if err := checksRemove([]string{"gofmt", "--global"}); err != nil {
		t.Fatal(err)
	}
	if g, _ := checks.Load(sharedChecksPath()); g == nil || len(g.Checks) != 0 {
		t.Errorf("the shared copy must follow: %+v", g)
	}
	os.Remove(globalChecksPath())
	if err := syncSharedChecks(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sharedChecksPath()); err == nil {
		t.Error("with no global file the shared copy must go")
	}
}

func TestChecksInit(t *testing.T) {
	project := isolate(t)
	os.WriteFile(filepath.Join(project, "go.mod"), []byte("module x\n"), 0o644)
	os.MkdirAll(filepath.Join(project, "node_modules", ".bin"), 0o755)
	os.WriteFile(filepath.Join(project, "node_modules", ".bin", "eslint"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	os.WriteFile(filepath.Join(project, "main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(project, "b.js"), []byte("x\n"), 0o644)
	initOut := capture(t, func() error { return checksInit([]string{project}) })
	f, _, err := checks.FindProject(project)
	if err != nil || f == nil || len(f.Checks) < 2 {
		t.Fatalf("starter: %+v %v", f, err)
	}
	// gofmt is the Go formatter: marked, first, and it repairs what it reports.
	if c := f.Checks[0]; c.ID != "gofmt" || !c.Format || len(c.Fix) == 0 {
		t.Errorf("gofmt: %+v", c)
	}
	// Code health: complexity and duplication, for the languages found.
	ids := map[string]bool{}
	for _, c := range f.Checks {
		ids[c.ID] = true
	}
	if !ids["complexity"] || !ids["duplication"] {
		t.Errorf("no code health checks: %+v", f.Checks)
	}
	// JavaScript has no formatter here, and init says that a run will refuse.
	if !strings.Contains(initOut, "No formatter for .js files") {
		t.Errorf("init output: %s", initOut)
	}
	// A second init keeps the checks and adds only what is missing.
	before, _ := os.ReadFile(filepath.Join(project, ".keel", "checks.json"))
	again := capture(t, func() error { return checksInit([]string{project}) })
	after, _ := os.ReadFile(filepath.Join(project, ".keel", "checks.json"))
	if string(before) != string(after) || !strings.Contains(again, "kept") || !strings.Contains(again, "already has workflow-serial-gate") {
		t.Errorf("second init: %s", again)
	}
	// The starter's ESLint check runs the project's own binary, found relative to the project.
	os.WriteFile(filepath.Join(project, "a.js"), []byte("x\n"), 0o644)
	out := capture(t, func() error { return checksRun([]string{filepath.Join(project, "a.js"), "--project", project}) })
	if !strings.Contains(out, "passed   eslint") {
		t.Errorf("run: %s", out)
	}
}

func TestChecksEdit(t *testing.T) {
	project := isolate(t)
	script := filepath.Join(t.TempDir(), "editor.sh")
	write := func(body string) {
		os.WriteFile(script, []byte("#!/bin/sh\ncat > \"$1\" <<'EOT'\n"+body+"\nEOT\n"), 0o755)
		t.Setenv("VISUAL", script)
	}
	write(`{"checks":[{"id":"a","files":["*.go"],"run":["gofmt","-l","{file}"],"fail_on_output":true}]}`)
	if err := checksEdit([]string{"--project", project}); err != nil {
		t.Fatal(err)
	}
	if f, _, _ := checks.FindProject(project); f == nil || len(f.Checks) != 1 {
		t.Fatalf("saved: %+v", f)
	}
	write(`{"checks": [`)
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin, _ = os.Open(os.DevNull)
	if checksEdit([]string{"--project", project}) == nil {
		t.Error("an invalid file must not be saved")
	}
	if f, _, _ := checks.FindProject(project); f == nil || len(f.Checks) != 1 {
		t.Errorf("the file changed: %+v", f)
	}
}

func TestManagedSettingsRegisterPostToolUse(t *testing.T) {
	s := string(managedSettings())
	if !strings.Contains(s, `"PostToolUse"`) || !strings.Contains(s, "Edit|MultiEdit|Write") {
		t.Errorf("managed settings lack the PostToolUse hook: %s", s)
	}
	if !strings.Contains(s, `"defaultMode": "bypassPermissions"`) {
		t.Errorf("sandboxed sessions start without Claude's permission prompts: %s", s)
	}
}

func TestCommitAdvice(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".keel"), 0o755)
	// No makefile was written: the advice must not name one.
	if got := commitAdvice(dir); strings.Contains(got, "Makefile") || !strings.Contains(got, "add .keel\n") {
		t.Errorf("without makefile: %q", got)
	}
	os.WriteFile(filepath.Join(dir, "Makefile"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), nil, 0o644)
	if got := commitAdvice(dir); !strings.Contains(got, "add .gitignore .keel Makefile\n") {
		t.Errorf("with makefile: %q", got)
	}
}
