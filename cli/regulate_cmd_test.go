package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolate points the user's config at a temp folder and returns a project folder.
func isolate(t *testing.T) (project string) {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("KEEL_BUDGET_CONFIG", filepath.Join(cfg, "budget.json"))
	t.Setenv("HOME", t.TempDir())
	return t.TempDir()
}

func TestGlobalRulesOrder(t *testing.T) {
	g := &RuleSet{Allow: []string{"gh pr view", "make"}, Deny: []ProjectRule{{"npx", "Run the tool directly, not with npx."}}}
	p := &RuleSet{Allow: []string{"make test"}, Ask: []ProjectRule{{"make deploy", "Confirm before deploying."}}}
	for _, c := range []struct {
		line string
		want Decision
		rule string
	}{
		{"gh pr view 12", DecAllow, "global-allow-1"},
		{"npx jest", DecDeny, "global-deny-1"},
		{"make test", DecAllow, "project-allow-1"},
		{"make lint", DecAllow, "global-allow-2"},
		{"make deploy", DecAsk, "project-ask-1"},
		{"git push", DecDeny, "git-remote"},
	} {
		v := Regulate(c.line, Context{Global: g, Project: p})
		if v.Decision != c.want || len(v.Steps) == 0 || v.Steps[0].RuleID != c.rule {
			t.Errorf("%q: got %s %+v, want %s by %s", c.line, v.Decision, v.Steps, c.want, c.rule)
		}
	}
	// A project's deny beats the user's allow; the user's allow cannot beat a default deny.
	p2 := &RuleSet{Deny: []ProjectRule{{"gh", "Not in this project, use the web page."}}}
	if got := Regulate("gh pr view", Context{Global: g, Project: p2}).Decision; got != DecDeny {
		t.Errorf("project deny over global allow: %s", got)
	}
	if got := Regulate("git push", Context{Global: &RuleSet{Allow: []string{"git push"}}}).Decision; got != DecDeny {
		t.Errorf("global allow over default deny: %s", got)
	}
}

func TestAddRemoveList(t *testing.T) {
	project := isolate(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(regulateAdd([]string{"allow", "make", "test", "--project", project}))
	must(regulateAdd([]string{"allow", "make   test", "--project", project})) // duplicate, no change
	must(regulateAdd([]string{"deny", "npx", "--reason", "Run the tool directly.", "--project", project}))
	must(regulateAdd([]string{"ask", "npm install", "--reason", "Confirm packages.", "--global"}))
	must(regulateAdd([]string{"allow", "git push", "--global"})) // saved; the default deny still wins

	pr, err := loadProjectRules(project)
	if err != nil || pr == nil || len(pr.Allow) != 1 || len(pr.Deny) != 1 {
		t.Fatalf("project rules: %+v %v", pr, err)
	}
	g, err := loadGlobalRules()
	if err != nil || g == nil || len(g.Ask) != 1 || len(g.Allow) != 1 {
		t.Fatalf("global rules: %+v %v", g, err)
	}
	ctx, err := regFlags{project: project}.context()
	if err != nil {
		t.Fatal(err)
	}
	if Regulate("npm install", ctx).Decision != DecAsk || Regulate("make test", ctx).Decision != DecAllow || Regulate("git push", ctx).Decision != DecDeny {
		t.Error("added rules do not decide as expected")
	}
	if err := regulateAdd([]string{"maybe", "x", "--global"}); err == nil {
		t.Error("a bad decision must fail")
	}
	must(regulateList([]string{"--project", project}))
	must(regulateList([]string{"--global"}))

	must(regulateRemove([]string{"make", "test", "--project", project}))
	if err := regulateRemove([]string{"make", "test", "--project", project}); err == nil {
		t.Error("removing a missing rule must fail")
	}
	must(regulateRemove([]string{"deny", "npx", "--project", project}))
	pr, _ = loadProjectRules(project)
	if len(pr.Allow)+len(pr.Deny) != 0 {
		t.Errorf("rules left: %+v", pr)
	}
}

func TestAddNeedsReasonWhenNotInteractive(t *testing.T) {
	project := isolate(t)
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin, _ = os.Open(os.DevNull)
	if err := regulateAdd([]string{"deny", "npx", "--project", project}); err == nil {
		t.Error("deny without a reason must fail")
	}
	if pr, _ := loadProjectRules(project); pr != nil {
		t.Error("nothing may be saved")
	}
}

func TestEdit(t *testing.T) {
	project := isolate(t)
	script := filepath.Join(t.TempDir(), "editor.sh")
	write := func(body string) {
		os.WriteFile(script, []byte("#!/bin/sh\ncat > \"$1\" <<'EOT'\n"+body+"\nEOT\n"), 0o755)
		t.Setenv("VISUAL", script)
	}
	write(`{"allow": ["make", "jest"]}`)
	if err := regulateEdit([]string{"--project", project}); err != nil {
		t.Fatal(err)
	}
	pr, err := loadProjectRules(project)
	if err != nil || pr == nil || len(pr.Allow) != 2 {
		t.Fatalf("saved rules: %+v %v", pr, err)
	}
	// An invalid edit is refused and the file stays as it was (no terminal: the retry prompt gets no answer).
	write(`{"allow": [`)
	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin, _ = os.Open(os.DevNull)
	if err := regulateEdit([]string{"--project", project}); err == nil {
		t.Error("an invalid file must not be saved")
	}
	pr, _ = loadProjectRules(project)
	if pr == nil || len(pr.Allow) != 2 {
		t.Errorf("the file changed: %+v", pr)
	}
	// Global file, created from nothing.
	write(`{"deny": [{"command": "npx", "reason": "Run the tool directly."}]}`)
	if err := regulateEdit([]string{"--global"}); err != nil {
		t.Fatal(err)
	}
	if g, _ := loadGlobalRules(); g == nil || len(g.Deny) != 1 {
		t.Errorf("global: %+v", g)
	}
}

func TestListShowsSources(t *testing.T) {
	project := isolate(t)
	regulateAdd([]string{"allow", "make", "--project", project})
	regulateAdd([]string{"allow", "gh", "--global"})
	ctx, _ := regFlags{project: project}.context()
	var srcs []string
	for _, r := range rulesFor(ctx.Global, ctx.Project) {
		srcs = append(srcs, ruleSource(r.ID))
		if r.Desc == "" {
			t.Errorf("rule %s has no description", r.ID)
		}
	}
	got := strings.Join(srcs, ",")
	for _, w := range []string{"project", "global", "default"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing source %s in %s", w, got)
		}
	}
}
