package complexity

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Check measures one file, rel to root (a git work tree), and returns the findings of the functions
// that changed since HEAD. With all, every function over the standard is a finding, changed or not.
// An error wrapping ErrUnavailable means the check could not run here; any other error is about the
// file, such as one that does not parse.
func Check(root, rel string, limits Limits, all bool) ([]Finding, error) {
	p, err := planFor(Ext(rel), limits)
	if err != nil || len(p) == 0 {
		return nil, err
	}
	path := filepath.Join(root, rel)
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	now, err := measure(p, path, dir)
	if errors.Is(err, ErrUnavailable) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%s does not parse, so its complexity was not measured: %v", rel, err)
	}
	changed := func(int, int) bool { return true }
	var old []measured
	if !all {
		var ranges [][2]int
		var prev []byte
		ranges, prev, err = changes(root, rel)
		if err != nil {
			return nil, err
		}
		if ranges != nil {
			changed = func(s, e int) bool {
				for _, r := range ranges {
					if r[0] <= e && s <= r[1] {
						return true
					}
				}
				return false
			}
		}
		if prev != nil {
			old = measureCopy(p, rel, prev, dir)
		}
	}
	return judge(rel, now, old, changed, limits, all, strings.Split(string(src), "\n")), nil
}

// measureCopy measures the old version of a file from a copy with the same name. One that does not
// measure counts as absent, so its functions are judged as new: strict, but never too lenient.
func measureCopy(p plan, rel string, b []byte, dir string) []measured {
	tmp, err := os.MkdirTemp("", "keel-complexity-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, filepath.Base(rel))
	if os.WriteFile(path, b, 0o644) != nil {
		return nil
	}
	old, err := measure(p, path, dir)
	if err != nil {
		return nil
	}
	return old
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// changes returns the line ranges of the file that differ from HEAD, and the file's content at HEAD.
// A file HEAD does not have is new: nil ranges (everything changed) and nil content. Outside a git
// work tree everything counts as changed too.
func changes(root, rel string) ([][2]int, []byte, error) {
	if _, err := git(root, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return nil, nil, nil // not a repository, or no commit yet
	}
	prev, err := git(root, "show", "HEAD:./"+filepath.ToSlash(rel))
	if err != nil {
		return nil, nil, nil // not in HEAD: a new file
	}
	diff, err := git(root, "diff", "--no-ext-diff", "--no-color", "-U0", "HEAD", "--", rel)
	if err != nil {
		return nil, nil, fmt.Errorf("git diff %s: %v", rel, err)
	}
	ranges := [][2]int{}
	for _, l := range strings.Split(string(diff), "\n") {
		m := hunk.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		n := 1
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		if n == 0 { // lines were only removed, after line start: the lines on both sides changed
			ranges = append(ranges, [2]int{start, start + 1})
			continue
		}
		ranges = append(ranges, [2]int{start, start + n - 1})
	}
	return ranges, prev, nil
}

func git(dir string, args ...string) ([]byte, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}
