package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompleteDir(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	for _, d := range []string{".claude", ".claude-work", "projects/keel"} {
		os.MkdirAll(filepath.Join(h, d), 0o755)
	}
	os.WriteFile(filepath.Join(h, ".claude-file"), nil, 0o644)
	cases := map[string][]string{
		"~":           {"~/"},
		"~/":          {"~/projects/"},
		"~/.cl":       {"~/.claude-work/", "~/.claude/"},
		"~/.claude-":  {"~/.claude-work/"},
		"~/projects/": {"~/projects/keel/"},
		h + "/proj":   {h + "/projects/"},
		"~/nothing/x": nil,
	}
	for in, want := range cases {
		got := completeDir(in)
		if len(got) != len(want) {
			t.Errorf("%q: got %v, want %v", in, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: got %v, want %v", in, got, want)
			}
		}
	}
}

func TestFindToken(t *testing.T) {
	tok := "sk-ant-oat01-AbC_d-0123456789abcdefghijKLMNOP-xyzAA"
	cases := map[string]string{
		"\x1b[33m" + tok + "\x1b[0m\r\n":                            tok,
		"Your token:\r\n\x1b[2K" + tok + "\r\n\r\nStore this token": tok,
		"no token here": "",
		"sk-ant-short":  "",
	}
	for in, want := range cases {
		if got := findToken([]byte(in)); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
