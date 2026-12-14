package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHappierRecordRestoresEnv(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const id = "cmxnkh4jdbqyfsd2z8usjclh3"
	project := "/home/u/projects/app"
	sb := sandboxName(project, "web")
	if err := registerHappier(sb, id, happierRecord{Project: project, Account: "work", Kind: "main", Profile: "web"}); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := findHappier(id)
	if err != nil || !ok || rec.Sandbox != sb || rec.Account != "work" {
		t.Fatalf("find: %+v %v %v", rec, ok, err)
	}
	if !happierRegistered(sb, id) {
		t.Error("the broker no longer sees the registration")
	}
	t.Setenv("KEEL_ACCOUNT", "other")
	t.Setenv("KEEL_KIND", "control")
	if err := restoreHappierEnv(rec, project); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("KEEL_ACCOUNT") != "work" || os.Getenv("KEEL_KIND") != "main" || os.Getenv("KEEL_PROFILE") != "web" {
		t.Errorf("env %s %s %s", os.Getenv("KEEL_ACCOUNT"), os.Getenv("KEEL_KIND"), os.Getenv("KEEL_PROFILE"))
	}
	// Never on the host and never in another sandbox: a record that does not fit fails.
	if restoreHappierEnv(rec, "/home/u/projects/other") == nil {
		t.Error("another folder was accepted")
	}
	rec.Profile = "android"
	if restoreHappierEnv(rec, project) == nil {
		t.Error("a profile that does not give the sandbox was accepted")
	}
}

func TestHappierOldEmptyRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const id = "cmxm8vnliaq23sd2z0lj0z8ib"
	project := "/home/u/projects/app"
	dir := filepath.Join(happierDir(), sandboxName(project, "android"))
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, id), nil, 0o600)
	rec, ok, err := findHappier(id)
	if err != nil || !ok {
		t.Fatalf("find: %v %v", ok, err)
	}
	if err := restoreHappierEnv(rec, project); err != nil || os.Getenv("KEEL_PROFILE") != "android" {
		t.Errorf("old record: %v %s", err, os.Getenv("KEEL_PROFILE"))
	}
	rec.Sandbox = sandboxName(project, "web") // profile unknown: refuse rather than guess
	if restoreHappierEnv(rec, project) == nil {
		t.Error("an old record of another profile was accepted")
	}
}

func TestHappierUnknownSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, id := range []string{"", "cmxdsdufp7ntysd2zaogiw0sx", "../x"} {
		if _, ok, err := findHappier(id); ok || err != nil {
			t.Errorf("%q: %v %v", id, ok, err)
		}
	}
}

func TestHostClaudeSkipsKeel(t *testing.T) {
	self, _ := os.Executable()
	a, b := t.TempDir(), t.TempDir()
	os.Symlink(self, filepath.Join(a, "claude"))
	os.WriteFile(filepath.Join(b, "claude"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", a+string(os.PathListSeparator)+b)
	if p, err := hostClaude(); err != nil || p != filepath.Join(b, "claude") {
		t.Errorf("host claude %q %v", p, err)
	}
	t.Setenv("PATH", a)
	if _, err := hostClaude(); err == nil {
		t.Error("found itself as claude")
	}
}
