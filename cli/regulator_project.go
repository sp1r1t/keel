package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A project adds its own rules in <project>/.keel/regulator.json:
//
//	{
//	  "allow": ["make", "jest", "npm test", "npm run *"],
//	  "ask":   [{"command": "npm install", "reason": "Confirm before installing packages."}],
//	  "deny":  [{"command": "npx", "reason": "Install the tool and run it directly."}]
//	}
//
// A command is matched word by word from the program on, after wrappers were removed: "npm run"
// matches `npm run lint` and `npm run`, and a * matches any one word. A word with an expansion
// ($x) matches only *. The sandbox mounts .keel read-only, so the agent cannot edit its rules.

// ProjectRules are the rules of one project.
type ProjectRules struct {
	Path  string
	Allow []string
	Ask   []ProjectRule
	Deny  []ProjectRule
}

type ProjectRule struct {
	Command string `json:"command"`
	Reason  string `json:"reason"`
}

type projectFile struct {
	Allow []string      `json:"allow,omitempty"`
	Ask   []ProjectRule `json:"ask,omitempty"`
	Deny  []ProjectRule `json:"deny,omitempty"`
}

const projectRulesFile = ".keel/regulator.json"

// loadProjectRules reads a project's rules. A missing file is no rules and no error.
func loadProjectRules(dir string) (*ProjectRules, error) {
	p := filepath.Join(dir, projectRulesFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f projectFile
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	r := &ProjectRules{Path: p, Allow: f.Allow, Ask: f.Ask, Deny: f.Deny}
	for _, c := range r.Allow {
		if len(strings.Fields(c)) == 0 {
			return nil, fmt.Errorf("%s: an allow entry is empty", p)
		}
	}
	for kind, list := range map[string][]ProjectRule{"ask": r.Ask, "deny": r.Deny} {
		for _, x := range list {
			if len(strings.Fields(x.Command)) == 0 {
				return nil, fmt.Errorf("%s: a %s entry has no command", p, kind)
			}
			if strings.TrimSpace(x.Reason) == "" {
				return nil, fmt.Errorf("%s: %s %q needs a reason: it is what the agent is told", p, kind, x.Command)
			}
		}
	}
	return r, nil
}

// findProjectRules looks for the rules file in dir and its parents.
func findProjectRules(dir string) (*ProjectRules, error) {
	dir, _ = filepath.Abs(dir)
	for {
		if r, err := loadProjectRules(dir); r != nil || err != nil {
			return r, err
		}
		up := filepath.Dir(dir)
		if up == dir {
			return nil, nil
		}
		dir = up
	}
}

// matchCommand reports whether c starts with the words of pattern.
func matchCommand(c Cmd, pattern string) bool {
	toks := strings.Fields(pattern)
	if len(toks) == 0 || len(c.Words) < len(toks) {
		return false
	}
	for i, t := range toks {
		if t == "*" {
			continue
		}
		if c.Dynamic[i] || c.Words[i] != t {
			return false
		}
	}
	return true
}

// rulesFor returns the rules for a project: its denies and asks first, then the defaults' denies
// (a project cannot allow what the defaults deny), then its allows, then the other defaults.
func rulesFor(p *ProjectRules) []Rule {
	defs := defaultRules()
	if p == nil {
		return defs
	}
	var out []Rule
	add := func(kind Decision, list []ProjectRule) {
		for i, x := range list {
			x := x
			out = append(out, Rule{ID: fmt.Sprintf("project-%s-%d", kind, i+1), Decision: kind,
				Match:  func(c Cmd) bool { return matchCommand(c, x.Command) },
				Reason: func(Cmd) string { return x.Reason }})
		}
	}
	add(DecDeny, p.Deny)
	add(DecAsk, p.Ask)
	for _, r := range defs {
		if r.Decision == DecDeny {
			out = append(out, r)
		}
	}
	for i, a := range p.Allow {
		a := a
		out = append(out, Rule{ID: fmt.Sprintf("project-allow-%d", i+1), Decision: DecAllow,
			Match: func(c Cmd) bool { return matchCommand(c, a) }})
	}
	for _, r := range defs {
		if r.Decision != DecDeny {
			out = append(out, r)
		}
	}
	return out
}

// starterRules suggests an allow list from the files in a project folder.
func starterRules(dir string) projectFile {
	has := func(f string) bool { _, err := os.Stat(filepath.Join(dir, f)); return err == nil }
	var f projectFile
	if has("Makefile") || has("makefile") {
		f.Allow = append(f.Allow, "make")
	}
	if has("package.json") {
		f.Allow = append(f.Allow, "npm test", "npm run *", "node", "jest", "eslint", "prettier")
		f.Ask = append(f.Ask, ProjectRule{"npm install", "Confirm before installing packages."})
	}
	if has("go.mod") {
		f.Allow = append(f.Allow, "go build", "go test", "go vet", "go run", "gofmt")
	}
	if has("gradlew") || has("build.gradle") || has("build.gradle.kts") {
		f.Allow = append(f.Allow, "host gradle")
	}
	return f
}
