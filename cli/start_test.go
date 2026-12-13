package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestTakeFlag(t *testing.T) {
	got, rest := takeFlag([]string{"--account", "a", "--happier", "dir", "--", "--happier"}, "--happier")
	if !got || strings.Join(rest, " ") != "--account a dir -- --happier" {
		t.Errorf("got %v rest %v", got, rest)
	}
	if got, _ := takeFlag([]string{"dir"}, "--happier"); got {
		t.Error("flag found where there is none")
	}
}

func TestHappierLauncher(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KEEL_KIND", "")
	p, err := happierLauncher("/k/keel-claude", happierVars("o'x", "ios"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	out, err := exec.Command(p, "a b", "c").CombinedOutput() // keel-claude is missing: sh reports it
	_ = out
	for _, want := range []string{"export KEEL_ACCOUNT='o'\\''x'", "export KEEL_KIND='main'", "export KEEL_PROFILE='ios'", "exec '/k/keel-claude' \"$@\""} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in\n%s", want, b)
		}
	}
	if err == nil {
		t.Error("the launcher ran a missing keel-claude")
	}
	if p2, _ := happierLauncher("/k/keel-claude", happierVars("o'x", "ios")); p2 != p {
		t.Errorf("same settings, new file: %s and %s", p, p2)
	}
	t.Setenv("KEEL_KIND", "control") // started from a control session: the planning room is still main
	if v := happierVars("a", "android"); v["KEEL_KIND"] != "main" || v["KEEL_PROFILE"] != "" {
		t.Errorf("vars %v", v)
	}
}

func TestHappierCreatedID(t *testing.T) {
	out := []byte(`{"v":1,"ok":true,"kind":"session_create","data":{"session":{"id":"cmxm8vnliaq23sd2z0lj0z8ib"},"created":true}}`)
	if id := happierCreatedID(out); id != "cmxm8vnliaq23sd2z0lj0z8ib" {
		t.Errorf("id %q", id)
	}
	if id := happierCreatedID([]byte("(node) warning\n{")); id != "" {
		t.Errorf("id from no JSON: %q", id)
	}
}
