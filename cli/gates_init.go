package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Gate goals for keel run, written by keel checks init from the project's toolchain, so that a new
// project needs no hand-written makefile (see design/smooth-sailing.md).

const (
	serialGate = "workflow-serial-gate"
	finalGate  = "workflow-final-gate"
)

// gateRecipes returns the commands of the two gates for the project's toolchain, or nil when Keel
// does not know it. Commands are makefile recipe lines.
func gateRecipes(dir string) (serial, final []string, toolchain string) {
	has := func(f string) bool { _, err := os.Stat(filepath.Join(dir, f)); return err == nil }
	switch {
	case has("go.mod"):
		return []string{"go vet ./...", "go test ./..."},
			[]string{`@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }`}, "Go"
	case has("package.json"):
		scripts := npmScripts(dir)
		test := "node --test"
		if s := scripts["test"]; s != "" && !strings.Contains(s, "no test specified") {
			test = "npm test"
		}
		serial = []string{`@for f in $$(find . -name node_modules -prune -o -name .git -prune -o -name '*.js' -print -o -name '*.mjs' -print -o -name '*.cjs' -print); do node --check "$$f" || exit 1; done`, test}
		if scripts["lint"] != "" {
			final = append(final, "npm run lint")
		}
		if scripts["build"] != "" {
			final = append(final, "npm run build")
		}
		return serial, final, "Node"
	case has("pyproject.toml") || has("setup.py") || has("requirements.txt"):
		return []string{"python3 -m pytest -q"}, nil, "Python"
	case has("Cargo.toml"):
		return []string{"cargo test"}, []string{"cargo fmt --check", "cargo clippy -- -D warnings"}, "Rust"
	}
	return nil, nil, ""
}

func npmScripts(dir string) map[string]string {
	var p struct {
		Scripts map[string]string `json:"scripts"`
	}
	b, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	json.Unmarshal(b, &p)
	if p.Scripts == nil {
		return map[string]string{}
	}
	return p.Scripts
}

// makefilePath is the project's makefile, or the path of a new one.
func makefilePath(dir string) (string, bool) {
	for _, n := range []string{"Makefile", "makefile", "GNUmakefile"} {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
	}
	return filepath.Join(dir, "Makefile"), false
}

func hasGoal(text, goal string) bool {
	return regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(goal) + `\s*:`).MatchString(text)
}

// initGates appends the gate goals the makefile lacks. Goals that exist are never changed. It returns
// what it did, for the summary.
func initGates(dir string) (string, error) {
	path, exists := makefilePath(dir)
	old := ""
	if exists {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		old = string(b)
	}
	needSerial, needFinal := !hasGoal(old, serialGate), !hasGoal(old, finalGate)
	if !needSerial && !needFinal {
		return fmt.Sprintf("gates: %s already has %s and %s", filepath.Base(path), serialGate, finalGate), nil
	}
	serial, final, toolchain := gateRecipes(dir)
	if serial == nil && needSerial {
		return fmt.Sprintf("gates: none written, since Keel knows no toolchain here. Add the goals %s (fast: lint and tests) and %s (everything) to %s yourself",
			serialGate, finalGate, filepath.Base(path)), nil
	}
	var b strings.Builder
	b.WriteString(old)
	if old != "" && !strings.HasSuffix(old, "\n") {
		b.WriteString("\n")
	}
	if old != "" {
		b.WriteString("\n")
	}
	var added []string
	if needSerial {
		fmt.Fprintf(&b, ".PHONY: %s\n# Gate of keel run after each group: fast checks and the unit tests.\n%s:\n", serialGate, serialGate)
		for _, l := range serial {
			fmt.Fprintf(&b, "\t%s\n", l)
		}
		added = append(added, serialGate)
	}
	if needFinal {
		if needSerial {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, ".PHONY: %s\n# Final gate of keel run: everything.\n%s: %s\n", finalGate, finalGate, serialGate)
		for _, l := range final {
			fmt.Fprintf(&b, "\t%s\n", l)
		}
		added = append(added, finalGate)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	verb := "added"
	if !exists {
		verb = "wrote"
	}
	return fmt.Sprintf("gates: %s %s to %s (%s)", verb, strings.Join(added, " and "), filepath.Base(path), toolchain), nil
}
