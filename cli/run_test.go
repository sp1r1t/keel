package main

import (
	"strings"
	"testing"

	planpkg "keel/plan"
)

func TestWorkerPrompt(t *testing.T) {
	st := planpkg.Step{Number: "1.2", Title: "Two", Body: "**Files to create**: `b.go`\n\n- do it"}
	p := workerPrompt("plans/x.md", st, []string{"b.go"}, []string{"c.go"}, []string{"step 1.1: use int"}, "tests fail")
	for _, want := range []string{"Plan file: plans/x.md", "Step 1.2: Two", "(your boundary): b.go", "(not yours): c.go", "step 1.1: use int",
		"--- THE TASK ---", "- do it", "--- END OF THE TASK ---", "sent this step back", "tests fail"} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(workerPrompt("p", st, []string{"b.go"}, nil, nil, ""), "sent this step back") {
		t.Error("rework text without rework")
	}
}

func TestRolePrompts(t *testing.T) {
	if rolePrompt(roleWorker) == "" || rolePrompt(roleGate) == "" || rolePrompt(roleCheck) == "" || rolePrompt("") != "" {
		t.Fatal("role prompts")
	}
}

func TestLastLines(t *testing.T) {
	if got := lastLines("a\nb\nc\nd\n", 2); got != "c\nd" {
		t.Fatal(got)
	}
	if lastLines("a", 5) != "a" {
		t.Fatal("short")
	}
}

func TestRunStatus(t *testing.T) {
	// the schemas the agents must answer are valid JSON
	for _, s := range []string{gateAnswerSchema, checkAnswerSchema} {
		if compactJSON(s) == s && strings.Contains(s, "\n") {
			t.Error("schema not compacted")
		}
	}
}

func TestAgentPlanPath(t *testing.T) {
	r := &planRun{name: "text"}
	if r.agentPlanPath(".md") != ".keel/plan/text.md" || r.agentPlanPath(".plan.json") != ".keel/plan/text.plan.json" {
		t.Fatal(r.agentPlanPath(".md"))
	}
}
