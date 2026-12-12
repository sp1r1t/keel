package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The project setup of a run: the commands in the project's .keel/setup that install what git does not
// hold (npm ci for node_modules). They run in the factory worktree, on the host, before the tool check,
// and again only when the setup or the dependency files change. See keel docs orchestrator.

// SetupFile is where a project names its setup commands, one per line, relative to the project folder.
const SetupFile = ".keel/setup"

// depFiles are the files that decide what a setup installs. The setup runs on the host, outside the
// sandbox, so it only runs while these are as the user committed them: an agent that changed a lock
// file on the branch must not get its install scripts run on the host.
var depFiles = []string{"package.json", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", ".npmrc",
	"go.mod", "go.sum", "requirements.txt", "pyproject.toml", "poetry.lock", "uv.lock", "Cargo.toml", "Cargo.lock",
	"Gemfile", "Gemfile.lock", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "gradle.properties"}

const setupTimeout = 15 * time.Minute

// setupCommands reads the project's setup: one shell command per line; blank lines and # comments
// are left out. nil when the project has none.
func setupCommands(repo string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(repo, SetupFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cmds []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			cmds = append(cmds, l)
		}
	}
	return cmds, nil
}

// changedDepFiles lists the dependency files of the worktree that differ from the repository's
// current commit, or that the commit does not have.
func changedDepFiles(repo, worktree string) []string {
	head, err := gitIn(repo, "rev-parse", "HEAD")
	if err != nil {
		return nil
	}
	var changed []string
	for _, f := range depFiles {
		cur, curErr := os.ReadFile(filepath.Join(worktree, f))
		committed, comErr := exec.Command("git", "-C", repo, "show", head+":"+f).Output()
		switch {
		case curErr != nil && comErr != nil: // in neither
		case curErr != nil || comErr != nil || !bytes.Equal(cur, committed):
			changed = append(changed, f)
		}
	}
	return changed
}

// setupStamp names what the last setup ran with: the commands and the dependency files.
func setupStamp(worktree string, cmds []string) string {
	h := sha256.New()
	fmt.Fprintln(h, strings.Join(cmds, "\n"))
	for _, f := range depFiles {
		if b, err := os.ReadFile(filepath.Join(worktree, f)); err == nil {
			fmt.Fprintf(h, "%s %d\n", f, len(b))
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// stampPath is kept in the worktree's own git folder: it goes when the worktree goes (keel run clean).
func stampPath(worktree string) (string, error) {
	dir, err := gitIn(worktree, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", fmt.Errorf("the factory worktree has no git folder: %s", dir)
	}
	return filepath.Join(dir, "keel-setup"), nil
}

// setupProject runs the project's setup in the worktree when it has not run with these commands and
// dependency files yet.
func (r *planRun) setupProject(ctx context.Context) error {
	cmds, err := setupCommands(r.repo)
	if err != nil || len(cmds) == 0 {
		return err
	}
	stampFile, err := stampPath(r.worktree)
	if err != nil {
		return err
	}
	stamp := setupStamp(r.worktree, cmds)
	if b, err := os.ReadFile(stampFile); err == nil && strings.TrimSpace(string(b)) == stamp {
		return nil
	}
	if changed := changedDepFiles(r.repo, r.worktree); len(changed) > 0 {
		return fmt.Errorf("the run did not start: the project setup (%s) runs on the host, and the branch %s changed %s since your last commit. "+
			"Review the change; to accept it, commit it to your repository (or merge the branch), then run again",
			SetupFile, r.branch, strings.Join(changed, ", "))
	}
	env := append(os.Environ(), projectEnv(r.repo)...)
	for _, c := range cmds {
		r.logf("project setup: %s", c)
		cctx, cancel := context.WithTimeout(ctx, setupTimeout)
		cmd := exec.CommandContext(cctx, "sh", "-c", c)
		cmd.Dir, cmd.Env = r.worktree, env
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			return fmt.Errorf("the run did not start: the project setup failed (%s): %v\n%s\nFix %s, or the project, and run again",
				c, err, lastLines(string(out), 15), SetupFile)
		}
	}
	return os.WriteFile(stampFile, []byte(stamp+"\n"), 0o644)
}
