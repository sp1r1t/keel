package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveSession(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	acct := filepath.Join(h, ".claude")
	write := func(dir, id string) string {
		p := filepath.Join(dir, "projects", "-p", id+".jsonl")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("{}\n"), 0o644)
		return p
	}
	host := write(acct, "aaaa1111-0000")
	sandboxed := write(filepath.Join(homesRoot(), "k-app-1"), "bbbb2222-0000")
	write(acct, "bbbb3333-0000")
	c := &Config{Accounts: map[string]Account{acct: {}}}

	if id, tr, err := resolveSession(c, "aaaa"); err != nil || id != "aaaa1111-0000" || tr != host {
		t.Errorf("host prefix: %s %s %v", id, tr, err)
	}
	if id, tr, err := resolveSession(c, "bbbb2"); err != nil || id != "bbbb2222-0000" || tr != sandboxed {
		t.Errorf("sandbox prefix: %s %s %v", id, tr, err)
	}
	if _, _, err := resolveSession(c, "bbbb"); err == nil || !strings.Contains(err.Error(), "2 sessions start with bbbb") {
		t.Errorf("ambiguous: %v", err)
	}
	if _, _, err := resolveSession(c, "cccc"); err == nil {
		t.Error("unknown prefix found something")
	}
	if _, _, err := resolveSession(c, "../x"); err == nil {
		t.Error("a path was accepted")
	}
}
