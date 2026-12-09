package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSandboxMD(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "CLAUDE.md")
	read := func() string { b, _ := os.ReadFile(p); return string(b) }

	if s, err := installSandboxMD(p); err != nil || s != "created" {
		t.Fatalf("create: %q %v", s, err)
	}
	if !strings.Contains(read(), "keel regulate add allow") || !strings.Contains(read(), sandboxMDEnd) {
		t.Error("the regulator hint is missing")
	}
	if s, _ := installSandboxMD(p); s != "up to date" {
		t.Errorf("second run: %q", s)
	}

	// The user's text outside the markers survives, and Keel's part is refreshed.
	mine := "My own rule: no emojis.\n"
	stale := strings.Replace(read(), "Always put every command", "STALE TEXT", 1)
	os.WriteFile(p, []byte(mine+stale+"\nMore of mine.\n"), 0o644)
	if s, _ := installSandboxMD(p); s != "updated" {
		t.Errorf("stale run: %q", s)
	}
	got := read()
	if strings.Contains(got, "STALE TEXT") || !strings.HasPrefix(got, mine) || !strings.Contains(got, "More of mine.") {
		t.Errorf("update lost or kept the wrong text:\n%s", got)
	}
	if strings.Count(got, sandboxMDEnd) != 1 {
		t.Error("the block must appear once")
	}

	// An older file without markers is kept as a backup and replaced.
	os.WriteFile(p, []byte("# old instructions\n"), 0o644)
	s, err := installSandboxMD(p)
	if err != nil || !strings.HasPrefix(s, "replaced") {
		t.Fatalf("old file: %q %v", s, err)
	}
	if b, _ := os.ReadFile(p + ".bak"); string(b) != "# old instructions\n" {
		t.Error("the old file was not kept")
	}
}
