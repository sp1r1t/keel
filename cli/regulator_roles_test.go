package main

import "testing"

func TestRoleRules(t *testing.T) {
	cases := []struct {
		role, line string
		want       Decision
	}{
		{"worker", "make test", DecDeny},
		{"check", "make lint", DecDeny},
		{"gate", "make workflow-serial-gate", DecNone}, // the gate may run make: no role rule, nothing else decides
		{"", "make test", DecNone},                     // the main session is unchanged
		{"worker", "git commit -m x", DecDeny},
		{"worker", "git add -A", DecDeny},
		{"worker", "git checkout main", DecDeny},
		{"worker", "git branch x", DecDeny},
		{"worker", "git rm old.go", DecAllow},
		{"worker", "git mv a b", DecAllow},
		{"worker", "git status && git diff --stat", DecAllow},
		{"worker", "git stash list", DecAllow},
		{"worker", "git stash", DecDeny},
		{"gate", "git rm old.go", DecDeny},
		{"gate", "git diff", DecAllow},
		{"check", "git reset --hard", DecDeny},
		{"check", "git log --oneline", DecAllow},
		{"", "git commit -m x", DecAsk}, // main session still asks
		{"", "git rm old.go", DecAsk},
		{"worker", "echo hi | tee out && make", DecDeny},
	}
	for _, c := range cases {
		if got := Regulate(c.line, Context{Role: c.role}).Decision; got != c.want {
			t.Errorf("role %q: %s = %v, want %v", c.role, c.line, got, c.want)
		}
	}
}

func TestValidRole(t *testing.T) {
	if validRole("worker") != "worker" || validRole("root") != "" || validRole("") != "" {
		t.Fatal("validRole")
	}
}

func TestRoleDenyBeatsProjectAllow(t *testing.T) {
	p := &RuleSet{Allow: []string{"make *"}}
	if got := Regulate("make test", Context{Role: "worker", Project: p}).Decision; got != DecDeny {
		t.Fatalf("a project allow overrode a role deny: %v", got)
	}
	if got := Regulate("make test", Context{Project: p}).Decision; got != DecAllow {
		t.Fatalf("the main session lost its project allow: %v", got)
	}
}

func TestKeelPlanIsRoutine(t *testing.T) {
	if got := Regulate("keel-plan check plans/x.md", Context{}).Decision; got != DecAllow {
		t.Fatalf("keel-plan: %v", got)
	}
}
