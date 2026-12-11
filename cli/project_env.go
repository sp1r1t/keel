package main

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// projectEnv reads the .keel/env of dir, or of the nearest folder above it that has one: the
// environment variables every command Keel runs in the project's sandboxes gets, one KEY=VALUE per
// line. A container image sets these in its Dockerfile; a Keel
// sandbox is shared by projects, so the project names them. Blank lines and # comments are skipped,
// and so are malformed lines and KEEL_ variables, which Keel sets itself.
func projectEnv(dir string) []string {
	dir, _ = filepath.Abs(dir)
	f, err := os.Open(filepath.Join(dir, ".keel", "env"))
	for err != nil {
		up := filepath.Dir(dir)
		if up == dir {
			return nil
		}
		dir = up
		f, err = os.Open(filepath.Join(dir, ".keel", "env"))
	}
	defer f.Close()
	var env []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok || !envKey.MatchString(key) || strings.HasPrefix(key, "KEEL_") {
			continue
		}
		env = append(env, line)
	}
	return env
}

// withEnv adds one --env flag per variable to an openshell argument list.
func withEnv(argv, env []string) []string {
	for _, e := range env {
		argv = append(argv, "--env", e)
	}
	return argv
}
