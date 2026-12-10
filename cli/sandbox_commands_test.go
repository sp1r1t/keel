package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSandboxCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "commands")
	if got, err := installSandboxCommands(dir); err != nil || got != "created" {
		t.Fatalf("%q %v", got, err)
	}
	for _, name := range []string{"impact-analysis.md", "plan-execution.md"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !strings.HasPrefix(string(b), "---\ndescription: ") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got, _ := installSandboxCommands(dir); got != "up to date" {
		t.Fatal(got)
	}
	os.WriteFile(filepath.Join(dir, "plan-execution.md"), []byte("edited"), 0o644)
	os.WriteFile(filepath.Join(dir, "mine.md"), []byte("mine"), 0o644)
	if got, _ := installSandboxCommands(dir); got != "updated" {
		t.Fatal(got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "mine.md")); string(b) != "mine" {
		t.Fatal("a file of the user's was touched")
	}
}

// The commands tell the agent to end with the handoff and the check, and must not name a make goal
// in a way a plan would copy.
func TestPlanCommandsMentionTheTools(t *testing.T) {
	b, _ := sandboxCommands.ReadFile("commands/plan-execution.md")
	for _, want := range []string{"keel-plan check", "keel run <plan name>", "## Implementation Plan", "AskUserQuestion", "workflow-serial-gate"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("plan-execution.md lacks %q", want)
		}
	}
}
