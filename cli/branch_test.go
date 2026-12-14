package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// branchRepo makes a repository on main with one commit, and a keel/ branch with one more, made
// the way keel run makes it. It returns the repository; the current folder is the repository.
func branchRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "demo")
	os.MkdirAll(repo, 0o755)
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := gitIn(dir, args...); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git(repo, "init", "-q", "-b", "main")
	git(repo, "config", "user.email", "t@t")
	git(repo, "config", "user.name", "t")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	git(repo, "add", "-A")
	git(repo, "commit", "-qm", "a")
	wd := branchDir(repo, "keel/login")
	if err := switchWorktree(repo, wd, "keel/login"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wd, "b.txt"), []byte("b\n"), 0o644)
	git(wd, "add", "-A")
	git(wd, "commit", "-qm", "b")
	t.Chdir(repo)
	return repo
}

func greenGate(t *testing.T, code int) *int {
	calls := 0
	old := mergeGate
	mergeGate = func(context.Context, string, string, string, string, string, []string) (int, string, error) {
		calls++
		return code, "gate output", nil
	}
	t.Cleanup(func() { mergeGate = old })
	return &calls
}

func TestBranchRemembersBase(t *testing.T) {
	repo := branchRepo(t)
	if got := branchBase(repo, "keel/login"); got != "main" {
		t.Fatalf("base = %q", got)
	}
}

func TestBranchMergeKeepsHistoryAndFastForwards(t *testing.T) {
	repo := branchRepo(t)
	// main moved on after the branch started: main is merged into the branch, then main
	// fast-forwards. The branch's own commit stays as it was.
	branchTip, _ := gitIn(repo, "rev-parse", "keel/login")
	os.WriteFile(filepath.Join(repo, "c.txt"), []byte("c\n"), 0o644)
	gitIn(repo, "add", "-A")
	gitIn(repo, "commit", "-qm", "c")
	calls := greenGate(t, 0)
	if err := branchMerge([]string{"login"}); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("gate ran %d times", *calls)
	}
	log, _ := gitIn(repo, "log", "--first-parent", "--format=%s", "main")
	if log != "Merge main into keel/login\nb\na" {
		t.Errorf("main history:\n%s", log)
	}
	if !isAncestor(repo, branchTip, "main") {
		t.Error("the branch's commit was rewritten")
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); err != nil {
		t.Error("the project folder did not get the branch's file")
	}
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", "refs/heads/keel/login"); err == nil {
		t.Error("the merged branch was kept")
	}
	if _, err := os.Stat(branchDir(repo, "keel/login")); err == nil {
		t.Error("the worktree was kept")
	}
	if _, err := os.Stat(runsDir(repo)); err == nil {
		t.Error("the empty runs folder was kept")
	}
}

func TestBranchMergeRedGateChangesNothing(t *testing.T) {
	repo := branchRepo(t)
	os.WriteFile(filepath.Join(repo, "c.txt"), []byte("c\n"), 0o644)
	gitIn(repo, "add", "-A")
	gitIn(repo, "commit", "-qm", "c")
	before, _ := gitIn(repo, "rev-parse", "keel/login")
	mainBefore, _ := gitIn(repo, "rev-parse", "main")
	greenGate(t, 2)
	err := branchMerge([]string{"login"})
	if err == nil || !strings.Contains(err.Error(), "nothing was merged") {
		t.Fatalf("err = %v", err)
	}
	after, _ := gitIn(repo, "rev-parse", "keel/login")
	mainAfter, _ := gitIn(repo, "rev-parse", "main")
	if before != after || mainBefore != mainAfter {
		t.Error("a red gate left the branch or main changed")
	}
}

func TestBranchMergeConflictChangesNothing(t *testing.T) {
	repo := branchRepo(t)
	os.WriteFile(filepath.Join(repo, "b.txt"), []byte("other\n"), 0o644)
	gitIn(repo, "add", "-A")
	gitIn(repo, "commit", "-qm", "other b")
	before, _ := gitIn(repo, "rev-parse", "keel/login")
	calls := greenGate(t, 0)
	err := branchMerge([]string{"login"})
	if err == nil || !strings.Contains(err.Error(), "conflicts with main in b.txt") {
		t.Fatalf("err = %v", err)
	}
	after, _ := gitIn(repo, "rev-parse", "keel/login")
	if before != after || *calls != 0 {
		t.Error("a conflict changed the branch or ran the gate")
	}
	if dirty := dirtyFiles(branchDir(repo, "keel/login")); len(dirty) > 0 {
		t.Errorf("the worktree was left dirty: %v", dirty)
	}
}

func TestBranchMergeRefusesDirtyProject(t *testing.T) {
	repo := branchRepo(t)
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("edited\n"), 0o644)
	greenGate(t, 0)
	if err := branchMerge([]string{"login"}); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("err = %v", err)
	}
}

func TestBranchDropRefusesUnmerged(t *testing.T) {
	repo := branchRepo(t)
	if err := branchDrop([]string{"login"}); err == nil || !strings.Contains(err.Error(), "not in its base (1)") {
		t.Fatalf("err = %v", err)
	}
	if err := branchDrop([]string{"login", "--force"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gitIn(repo, "rev-parse", "--verify", "--quiet", "refs/heads/keel/login"); err == nil {
		t.Error("the branch is still there")
	}
}
