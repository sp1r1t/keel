// Package headcopy writes a copy of the files at HEAD, for the checks that compare a change with the
// last commit.
package headcopy

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// HasHead says whether dir is in a git work tree with a commit.
func HasHead(dir string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD").Run() == nil
}

// Export writes the files of dir as HEAD has them into to. It only reads the repository: in a
// sandbox .git is read-only, so a git worktree, which writes into .git, cannot be made there.
func Export(dir, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	var archive, errb bytes.Buffer
	git := exec.Command("git", "archive", "--format=tar", "HEAD:./")
	git.Dir, git.Stdout, git.Stderr = dir, &archive, &errb
	if err := git.Run(); err != nil {
		return fmt.Errorf("git archive of HEAD failed: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	errb.Reset()
	tar := exec.Command("tar", "-x", "-C", to)
	tar.Stdin, tar.Stderr = &archive, &errb
	if err := tar.Run(); err != nil {
		return fmt.Errorf("unpacking HEAD failed: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}
