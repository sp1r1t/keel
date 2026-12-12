package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A repository without a commit gets a message that says what to do, not git's "invalid reference".
func TestSwitchWorktreeWithoutACommit(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	err := switchWorktree(repo, filepath.Join(t.TempDir(), "w"), "keel/x")
	if err == nil || !strings.Contains(err.Error(), "no commit yet") {
		t.Fatal(err)
	}
}

func TestSetupRunsOnceAndNotOnAChangedLockFile(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	os.MkdirAll(filepath.Join(repo, ".keel"), 0o755)
	// The setup counts its runs in a file outside the worktree.
	count := filepath.Join(t.TempDir(), "count")
	os.WriteFile(filepath.Join(repo, SetupFile), []byte("# install\n\necho x >> "+count+"\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "package-lock.json"), []byte("{}\n"), 0o644)
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "one")
	wt := filepath.Join(t.TempDir(), "runs", "w")
	if err := switchWorktree(repo, wt, "keel/x"); err != nil {
		t.Fatal(err)
	}
	r := &planRun{repo: repo, worktree: wt, branch: "keel/x"}
	runs := func() int { b, _ := os.ReadFile(count); return strings.Count(string(b), "x") }

	if err := r.setupProject(context.Background()); err != nil || runs() != 1 {
		t.Fatalf("first run: %v, %d", err, runs())
	}
	if err := r.setupProject(context.Background()); err != nil || runs() != 1 {
		t.Fatalf("nothing changed, so no second run: %v, %d", err, runs())
	}
	// An agent changed the lock file on the branch: the setup would run its choice on the host.
	os.WriteFile(filepath.Join(wt, "package-lock.json"), []byte(`{"evil":1}`+"\n"), 0o644)
	err := r.setupProject(context.Background())
	if err == nil || !strings.Contains(err.Error(), "changed package-lock.json") || runs() != 1 {
		t.Fatalf("changed lock file: %v, %d", err, runs())
	}
	// Once the user commits the same lock file, the setup runs again.
	os.WriteFile(filepath.Join(repo, "package-lock.json"), []byte(`{"evil":1}`+"\n"), 0o644)
	gitT(t, repo, "commit", "-qam", "accept")
	if err := r.setupProject(context.Background()); err != nil || runs() != 2 {
		t.Fatalf("accepted: %v, %d", err, runs())
	}
}

func TestInitFindsTheLanguageAndSetupOfANewProject(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}\n"), 0o644)
	if g := healthGlobs(dir); len(g) == 0 || g[0] != "**/*.js" {
		t.Errorf("a package.json without code is still a JavaScript project: %v", g)
	}
	if c, _ := setupFor(dir); c != "npm install" {
		t.Errorf("setup without a lock file: %q", c)
	}
	os.WriteFile(filepath.Join(dir, "package-lock.json"), []byte("{}\n"), 0o644)
	if c, _ := setupFor(dir); c != "npm ci" {
		t.Errorf("setup with a lock file: %q", c)
	}
}
