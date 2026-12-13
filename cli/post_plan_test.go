package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPostPlanHooksSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	project := t.TempDir()
	hooks := func() string {
		h, _, err := postPlanHooks(project)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(h, ",")
	}
	if got := hooks(); got != "simplify" {
		t.Fatalf("default: %q", got)
	}
	os.MkdirAll(filepath.Join(project, ".claude", "commands"), 0o755)
	os.WriteFile(filepath.Join(project, ".claude", "commands", "review.md"), []byte("---\ndescription: x\n---\n\nReview $ARGUMENTS.\n"), 0o644)
	if err := runHooksCmd([]string{"on", "review", project}); err != nil {
		t.Fatal(err)
	}
	if got := hooks(); got != "simplify,review" {
		t.Errorf("after on review: %q", got)
	}
	if err := runHooksCmd([]string{"off", "simplify", project}); err != nil {
		t.Fatal(err)
	}
	if got := hooks(); got != "review" {
		t.Errorf("after off simplify: %q", got)
	}
	if err := runHooksCmd([]string{"on", "nosuch", project}); err == nil {
		t.Error("a command that does not exist was turned on")
	}
	// A global setting applies where the project sets none; the project's replaces it.
	if err := runHooksCmd([]string{"off", "simplify", "--global", project}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if h, _, _ := postPlanHooks(other); len(h) != 0 {
		t.Errorf("global off: %v", h)
	}
	if got := hooks(); got != "review" {
		t.Errorf("project setting kept: %q", got)
	}
}

func TestHookCommandAndPrompt(t *testing.T) {
	project := t.TempDir()
	text, err := hookCommand(project, "simplify")
	if err != nil || strings.HasPrefix(text, "---") || !strings.Contains(text, "# Simplify") {
		t.Fatalf("Keel's simplify without front matter: %v\n%.80s", err, text)
	}
	if _, err := hookCommand(project, "../x"); err == nil {
		t.Error("a path was taken as a command name")
	}
	p := hookPrompt("plans/p.md", "abc123", []string{"a.js", "b.js"}, "review", "Review $ARGUMENTS now.")
	for _, want := range []string{"git diff abc123", "a.js, b.js", "--- THE TASK: /review abc123 ---", "Review abc123 now."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
}
