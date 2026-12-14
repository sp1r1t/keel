package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitGates(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"node --test","lint":"eslint ."}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("build:\n\techo hi\n\nworkflow-final-gate:\n\techo mine\n"), 0o644)
	msg, err := initGates(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "Makefile"))
	mk := string(b)
	if !strings.Contains(mk, "workflow-serial-gate:\n") || !strings.Contains(mk, "\tnpm test\n") ||
		strings.Count(mk, "workflow-final-gate:") != 1 || !strings.HasPrefix(mk, "build:\n\techo hi\n") {
		t.Errorf("Makefile:\n%s", mk)
	}
	if !strings.Contains(msg, "added workflow-serial-gate to") {
		t.Errorf("msg = %s", msg)
	}
	// Unknown toolchain: nothing written, the message says what to add.
	empty := t.TempDir()
	msg, _ = initGates(empty)
	if _, err := os.Stat(filepath.Join(empty, "Makefile")); err == nil || !strings.Contains(msg, "Keel knows no toolchain") {
		t.Errorf("unknown toolchain: %s", msg)
	}
	// Go: both goals in a new makefile.
	g := t.TempDir()
	os.WriteFile(filepath.Join(g, "go.mod"), []byte("module x\n"), 0o644)
	initGates(g)
	b, _ = os.ReadFile(filepath.Join(g, "Makefile"))
	if !strings.Contains(string(b), "\tgo test ./...\n") || !strings.Contains(string(b), "workflow-final-gate: workflow-serial-gate\n") {
		t.Errorf("Go Makefile:\n%s", b)
	}
}
