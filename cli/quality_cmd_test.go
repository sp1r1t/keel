package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"keel/checks"
)

func TestQualityOnOff(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.py"), []byte("print(1)\n"), 0o644)
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	exec.Command("git", "-C", dir, "add", ".").Run()
	load := func() *checks.File {
		f, err := checks.Load(filepath.Join(dir, checks.ProjectFile))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	out := capture(t, func() error { return qualityCmd([]string{"on", "complexity", "--project", dir}) })
	if !strings.Contains(out, "complexity is on") {
		t.Fatal(out)
	}
	f := load()
	if len(f.Checks) != 1 || f.Checks[0].ID != "complexity" || strings.Join(f.Checks[0].Files, " ") != "**/*.py" || f.Checks[0].Run[1] != "complexity" {
		t.Fatalf("%+v", f.Checks)
	}
	// on again replaces an edited check instead of adding a second one.
	f.Checks[0].Timeout = 5
	f.Save()
	capture(t, func() error { return qualityCmd([]string{"on", "complexity", "--project", dir}) })
	if f = load(); len(f.Checks) != 1 || f.Checks[0].Timeout != 60 {
		t.Fatalf("%+v", f.Checks)
	}
	if out := capture(t, func() error { return qualityCmd([]string{"list", "--project", dir}) }); !strings.Contains(out, "on: **/*.py") || !strings.Contains(out, "mutation     not built yet") {
		t.Fatal(out)
	}
	if err := qualityCmd([]string{"on", "mutation", "--project", dir}); err == nil || !strings.Contains(err.Error(), "not built yet") {
		t.Fatal(err)
	}
	capture(t, func() error { return qualityCmd([]string{"on", "duplication", "--project", dir}) })
	if f = load(); len(f.Checks) != 2 || f.Checks[1].ID != "duplication" || f.Checks[1].Run[1] != "duplication" {
		t.Fatalf("%+v", f.Checks)
	}
	capture(t, func() error { return qualityCmd([]string{"off", "duplication", "--project", dir}) })
	capture(t, func() error { return qualityCmd([]string{"off", "complexity", "--project", dir}) })
	if f = load(); len(f.Checks) != 0 {
		t.Fatalf("%+v", f.Checks)
	}
}
