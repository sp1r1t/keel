package main

import (
	"os"
	"path/filepath"
	"strings"
)

// ignoreEntries returns what the project's toolchain generates and git should not track: the
// installed packages and build output that a worker's commit would otherwise pick up.
func ignoreEntries(dir string) []string {
	has := func(f string) bool { _, err := os.Stat(filepath.Join(dir, f)); return err == nil }
	switch {
	case has("go.mod"):
		return nil
	case has("package.json"):
		return []string{"node_modules/"}
	case has("pyproject.toml") || has("setup.py") || has("requirements.txt"):
		return []string{"__pycache__/", ".venv/", ".pytest_cache/"}
	case has("Cargo.toml"):
		return []string{"target/"}
	}
	return nil
}

// initIgnore adds the toolchain's generated folders to .gitignore, creating it when missing. An
// entry already there, with or without its slash, is kept as it is. It returns the entries added.
func initIgnore(dir string) ([]string, error) {
	want := ignoreEntries(dir)
	if len(want) == 0 {
		return nil, nil
	}
	p := filepath.Join(dir, ".gitignore")
	old, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(old), "\n") {
		l = strings.TrimPrefix(strings.TrimSpace(l), "/")
		have[strings.TrimSuffix(l, "/")] = true
	}
	var added []string
	for _, e := range want {
		if !have[strings.TrimSuffix(e, "/")] {
			added = append(added, e)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	text := string(old)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += strings.Join(added, "\n") + "\n"
	return added, os.WriteFile(p, []byte(text), 0o644)
}
