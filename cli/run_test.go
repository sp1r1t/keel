package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitIn(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return out
}

func TestSwitchWorktree(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "one")
	wd := filepath.Join(t.TempDir(), "runs", "work")

	// a new plan: the worktree is made and the branch starts at the repository's commit
	if err := switchWorktree(repo, wd, "keel/one"); err != nil {
		t.Fatal(err)
	}
	if b := gitT(t, wd, "rev-parse", "--abbrev-ref", "HEAD"); b != "keel/one" {
		t.Fatal(b)
	}
	os.WriteFile(filepath.Join(wd, "new.go"), []byte("x"), 0o644)
	gitT(t, wd, "add", "-A")
	gitT(t, wd, "commit", "-q", "-m", "work of one")

	// a second plan in the same worktree: same path, other branch, nothing carried over
	if err := switchWorktree(repo, wd, "keel/two"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wd, "new.go")); err == nil {
		t.Fatal("work of plan one leaked into plan two")
	}

	// uncommitted work of a halted run is never overwritten
	os.WriteFile(filepath.Join(wd, "wip.go"), []byte("wip"), 0o644)
	err := switchWorktree(repo, wd, "keel/one")
	if err == nil || !strings.Contains(err.Error(), "uncommitted work") {
		t.Fatalf("a dirty worktree was switched: %v", err)
	}
	// .keel is Keel's own and never counts as work
	os.Remove(filepath.Join(wd, "wip.go"))
	os.MkdirAll(filepath.Join(wd, ".keel"), 0o755)
	os.WriteFile(filepath.Join(wd, ".keel", "regulator.json"), []byte("{}"), 0o644)
	if err := switchWorktree(repo, wd, "keel/one"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wd, "new.go")); err != nil {
		t.Fatal("the branch of plan one lost its work")
	}
	// the same branch again: nothing to do
	if err := switchWorktree(repo, wd, "keel/one"); err != nil {
		t.Fatal(err)
	}
}

func TestBranchDir(t *testing.T) {
	if got := branchDir("/p/demo", "keel/login"); got != "/p/demo-keel-runs/login" {
		t.Fatal(got)
	}
	if got := branchDir("/p/demo", "keel/ui/menu"); got != "/p/demo-keel-runs/ui-menu" {
		t.Fatal(got)
	}
}

func TestPlanBranch(t *testing.T) {
	for _, c := range []struct{ flag, sidecar, plan, want string }{
		{"", "", "login-form", "keel/login-form"},
		{"", "login", "login-form", "keel/login"},
		{"keel/auth", "login", "login-form", "keel/auth"},
	} {
		if got, err := planBranch(c.flag, c.sidecar, c.plan); err != nil || got != c.want {
			t.Errorf("%+v: %s %v", c, got, err)
		}
	}
	for _, bad := range []string{"a..b", "-x", "a b", "x.lock", "a//b"} {
		if _, err := planBranch(bad, "", "p"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestMultiStepPrompt(t *testing.T) {
	steps := []planpkg.Step{{Number: "1.1", Title: "Add a", Body: "body a"}, {Number: "1.2", Title: "Add b", Body: "body b"}}
	p := multiStepPrompt("plan.md", steps, []string{"a.js", "b.js"}, "", false)
	for _, want := range []string{"Your steps, in this order: 1.1, 1.2", "a.js, b.js", "body a", "--- STEP 1.2 ---"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "gate after your last steps") {
		t.Error("a new session is not told it continues")
	}
	if !strings.Contains(multiStepPrompt("plan.md", steps, nil, "", true), "gate after your last steps is green") {
		t.Error("a continued session is not told the gate was green")
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(stepsAnswerSchema), &v); err != nil {
		t.Fatalf("stepsAnswerSchema is not JSON: %v", err)
	}
}

// The first file of git status starts with a space when it is changed but not staged; a trimmed
// read once cut it to "rc/app.js", so the gate skipped src/app.js in every run.
func TestDirtyFilesKeepsTheFirstName(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	for _, f := range []string{"src/app.js", "src/b.js", "old.txt", ".keel/plan.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(repo, f)), 0o755)
		os.WriteFile(filepath.Join(repo, f), []byte("a\n"), 0o644)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "one")
	os.WriteFile(filepath.Join(repo, "src/app.js"), []byte("b\n"), 0o644) // " M": changed, not staged
	os.WriteFile(filepath.Join(repo, "src/b.js"), []byte("b\n"), 0o644)
	gitT(t, repo, "add", "src/b.js")                                      // "M ": staged
	gitT(t, repo, "mv", "old.txt", "z new.txt")                           // "R ": renamed, with a space
	os.WriteFile(filepath.Join(repo, "src/new.js"), []byte("n\n"), 0o644) // "??": untracked
	os.WriteFile(filepath.Join(repo, ".keel/plan.md"), []byte("b\n"), 0o644)
	got := strings.Join(dirtyFiles(repo), ",")
	if got != "src/app.js,src/b.js,z new.txt,src/new.js" {
		t.Fatal(got)
	}
}
