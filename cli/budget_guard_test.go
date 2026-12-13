package main

import (
	"encoding/json"
	"testing"
)

func TestBudgetGuard(t *testing.T) {
	cfg, state := "~/"+protectedDirs[0]+"/budget.toml", "/home/u/"+protectedDirs[1]+"/budget/s.json"
	grantCmd := "keel " + cmdGrant + " 0184 10"
	bash := func(cmd string) json.RawMessage { b, _ := json.Marshal(map[string]string{"command": cmd}); return b }
	file := func(p string) json.RawMessage {
		b, _ := json.Marshal(map[string]string{"file_path": p, "content": "x"})
		return b
	}
	cases := []struct {
		tool  string
		input json.RawMessage
		want  bool
	}{
		{"Bash", bash(grantCmd), true},
		{"Bash", bash("cd /tmp && " + grantCmd), true},
		{"Bash", bash("/home/u/.local/bin/keel " + cmdRevoke + " 0184"), true},
		{"Bash", bash("echo x > " + cfg), true},
		{"Bash", bash("echo x >> " + state), true},
		{"Bash", bash("cp /tmp/x " + cfg), true},
		{"Bash", bash("sed -i s/a/b/ " + cfg), true},
		{"Bash", bash("sqlite3 " + state + " 'delete from sessions'"), true},
		{"Bash", bash("echo 'unbalanced " + grantCmd), true}, // unreadable: judged by its words
		{"Bash", bash("cat " + cfg), false},                  // reading is allowed
		{"Bash", bash("grep -r limit " + state), false},
		{"Bash", bash("keel budget status 0184"), false},
		{"Bash", bash("keel budget sessions"), false},
		{"Bash", bash("echo 'run " + grantCmd + " to add more' > docs/x.md"), false}, // words in text
		{"Write", file(cfg), true},
		{"Edit", file(state), true},
		{"Write", file("docs/budget.md"), false},
		{"Read", file(cfg), false},
	}
	for _, c := range cases {
		if got := guardedCall(c.tool, c.input); got != c.want {
			t.Errorf("%s %s: guarded = %v, want %v", c.tool, c.input, got, c.want)
		}
	}
	// A Write whose content names the command is allowed.
	b, _ := json.Marshal(map[string]string{"file_path": "docs/x.md", "content": "Use keel " + cmdGrant + " <session> 10."})
	if guardedCall("Write", b) {
		t.Error("documentation that names the command was refused")
	}
}
