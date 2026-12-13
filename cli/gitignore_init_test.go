package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInitIgnore(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	added, err := initIgnore(dir)
	if err != nil || len(added) != 1 || added[0] != "node_modules/" {
		t.Fatalf("fresh Node project: added %v, %v", added, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); string(b) != "node_modules/\n" {
		t.Fatalf(".gitignore is %q", b)
	}
	if added, _ := initIgnore(dir); len(added) != 0 {
		t.Fatalf("second run added %v", added)
	}

	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("dist\n/node_modules"), 0o644)
	if added, _ := initIgnore(dir); len(added) != 0 {
		t.Fatalf("an existing /node_modules entry was not recognised: added %v", added)
	}

	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644)
	if added, _ := initIgnore(dir); added != nil {
		t.Fatalf("Go project: added %v", added)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err == nil {
		t.Fatal("Go project got a .gitignore")
	}
}
