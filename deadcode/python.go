package deadcode

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Python's dead code comes from vulture: a function, class, method, property, import or variable
// that no code in the project names, and code after a return. It is not reachability as in Go:
// a function only a dead function calls looks alive until that one is removed. Tests count as
// users, and vulture knows pytest's test functions and fixtures.

// vultureArgs: every finding (vulture's default), and nothing a decorator registers, such as a web
// route, a CLI command, a task or a property: a decorator is how frameworks call code by name.
var vultureArgs = []string{"--ignore-decorators", "@*"}

// skipDirs are folders of installed or generated code, left out when the files cannot come from git.
var skipDirs = map[string]bool{".git": true, ".venv": true, "venv": true, "env": true, "node_modules": true,
	"__pycache__": true, "build": true, "dist": true, ".tox": true, ".mypy_cache": true, ".pytest_cache": true,
	".gradle": true, ".idea": true}

func vultureAvailable() error {
	if _, err := exec.LookPath("vulture"); err != nil {
		return errors.New("vulture is not installed")
	}
	return nil
}

var vultureLine = regexp.MustCompile(`^(.+?):(\d+): (.+) \(\d+% confidence\)$`)

// parseError is how vulture names a file it cannot read: "a.py:1: invalid syntax at ...".
var parseError = regexp.MustCompile(`(?m)^.+:\d+: `)

func analyzePython(dir string) ([]Func, error) {
	if err := vultureAvailable(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	files, err := projectFiles(dir, []string{".py"})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(files) == 0 {
		return nil, nil
	}
	var out, errb bytes.Buffer
	cmd := exec.Command("vulture", append(append([]string{}, vultureArgs...), files...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, &out, &errb
	err = cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		return nil, fmt.Errorf("%w: vulture did not start: %v", ErrUnavailable, err)
	}
	stderr := strings.TrimSpace(errb.String())
	switch {
	case (code == 1 || code == 3) && parseError.MatchString(stderr):
		// A file that does not parse is named on stderr, with exit 1, or 3 when there is dead code too.
		return nil, fmt.Errorf("%w: the Python code does not parse, so dead code was not looked for:\n%s", errBuild, stderr)
	case code != 0 && code != 3: // 3: dead code found
		return nil, fmt.Errorf("%w: vulture failed with exit %d: %s", ErrUnavailable, code, stderr)
	}
	var dead []Func
	for _, l := range strings.Split(out.String(), "\n") {
		m := vultureLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		line, _ := strconv.Atoi(m[2])
		file := filepath.ToSlash(filepath.Clean(m[1]))
		dead = append(dead, Func{Pkg: file, Name: m[3], File: file, Line: line})
	}
	sort.SliceStable(dead, func(i, j int) bool {
		if dead[i].File != dead[j].File {
			return dead[i].File < dead[j].File
		}
		return dead[i].Line < dead[j].Line
	})
	return dead, nil
}

// projectFiles lists the project's files with these extensions, relative to dir: those git tracks
// or would track, or, outside git (a copy of HEAD), every one outside the folders of installed or
// built code.
func projectFiles(dir string, exts []string) ([]string, error) {
	args := []string{"-C", dir, "ls-files", "-co", "--exclude-standard", "--"}
	for _, e := range exts {
		args = append(args, "*"+e)
	}
	if out, err := exec.Command("git", args...).Output(); err == nil {
		var files []string
		for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, f)); err == nil { // deleted but not yet staged
				files = append(files, f)
			}
		}
		return files, nil
	}
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != dir && skipDirs[d.Name()] {
			return filepath.SkipDir
		}
		for _, e := range exts {
			if !d.IsDir() && strings.HasSuffix(p, e) {
				rel, _ := filepath.Rel(dir, p)
				files = append(files, rel)
				break
			}
		}
		return nil
	})
	return files, err
}
