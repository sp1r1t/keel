package main

import (
	"strings"
	"testing"
)

func TestUnruledPatterns(t *testing.T) {
	ctx := Context{Role: roleWorker}
	got := unruledPatterns([]string{
		"node --test a.test.js && curl https://example.com/x",
		"npx some-tool --fix && go get example.com/m",
		"curl -s https://other",
		"sed -i s/a/b/ x.js",
	}, ctx)
	want := []string{"curl", "npx some-tool", "go get"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("patterns = %q, want %q", got, want)
	}
}

func TestReportListsUnruled(t *testing.T) {
	lines := []ProgressLine{
		{Run: "r1", Kind: "runStarted", Branch: "keel/p"},
		{Run: "r1", Kind: "step", Group: "A", Step: "1.1", Unruled: []string{"curl"}},
		{Run: "r1", Kind: "step", Group: "A", Step: "1.2", Unruled: []string{"go get", "curl"}},
	}
	rep := buildReport(lines, "r1", "p", nil)
	rep.Worktree = "/home/u/projects/app-keel-runs/app"
	md := rep.markdown()
	for _, want := range []string{"## Refused for lack of a rule", "`curl`, `go get`",
		`keel regulate add allow "curl" --project /home/u/projects/app && keel regulate add allow "go get" --project /home/u/projects/app`} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if !strings.Contains(rep.terminal(200, style{}), "Refused for lack of a rule") {
		t.Error("terminal report lacks the section")
	}
}
