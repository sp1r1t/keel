package main

import (
	"bytes"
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

// RuleSet are the rules of one project.
type RuleSet struct {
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

// globalRulesPath is the user's own rules file, for every project: next to the budget config.
func globalRulesPath() string {
	return filepath.Join(filepath.Dir(configPath()), "regulator.json")
}

// loadGlobalRules reads the user's rules. A missing file is no rules and no error.
func loadGlobalRules() (*RuleSet, error) { return loadRuleFile(globalRulesPath()) }

// loadProjectRules reads a project's rules. A missing file is no rules and no error.
func loadProjectRules(dir string) (*RuleSet, error) {
	return loadRuleFile(filepath.Join(dir, projectRulesFile))
}

func loadRuleFile(p string) (*RuleSet, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseRuleSet(p, b)
}

// parseRuleSet checks the content of a rules file.
func parseRuleSet(p string, b []byte) (*RuleSet, error) {
	var f projectFile
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if err := dec.Decode(&struct{}{}); err == nil {
		return nil, fmt.Errorf("%s: more than one JSON value", p)
	}
	r := &RuleSet{Path: p, Allow: f.Allow, Ask: f.Ask, Deny: f.Deny}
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
func findProjectRules(dir string) (*RuleSet, error) {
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

// rulesFor returns the rules in the order they are checked: the project's denies and asks, the
// user's, the defaults' denies (nobody can allow what the defaults deny), the project's allows, the
// user's, then the other defaults. The first match decides.
func rulesFor(global, project *RuleSet) []Rule {
	defs := defaultRules()
	var out []Rule
	for _, set := range []struct {
		name string
		r    *RuleSet
	}{{"project", project}, {"global", global}} {
		if set.r != nil {
			out = append(out, set.r.rules(set.name, DecDeny, DecAsk)...)
		}
	}
	for _, r := range defs {
		if r.Decision == DecDeny {
			out = append(out, r)
		}
	}
	for _, set := range []struct {
		name string
		r    *RuleSet
	}{{"project", project}, {"global", global}} {
		if set.r != nil {
			out = append(out, set.r.rules(set.name, DecAllow)...)
		}
	}
	for _, r := range defs {
		if r.Decision != DecDeny {
			out = append(out, r)
		}
	}
	return out
}

// rules turns the entries of the given kinds into rules; source ("project" or "global") names them.
func (s *RuleSet) rules(source string, kinds ...Decision) []Rule {
	var out []Rule
	for _, kind := range kinds {
		switch kind {
		case DecAllow:
			for i, a := range s.Allow {
				a := a
				out = append(out, Rule{ID: fmt.Sprintf("%s-allow-%d", source, i+1), Decision: DecAllow, Desc: a,
					Match: func(c Cmd) bool { return matchCommand(c, a) }})
			}
		case DecAsk, DecDeny:
			list := s.Ask
			if kind == DecDeny {
				list = s.Deny
			}
			for i, x := range list {
				x := x
				out = append(out, Rule{ID: fmt.Sprintf("%s-%s-%d", source, kind, i+1), Decision: kind, Desc: x.Command,
					Match:  func(c Cmd) bool { return matchCommand(c, x.Command) },
					Reason: func(Cmd) string { return x.Reason }})
			}
		}
	}
	return out
}

// save writes the rule set to its path, atomically.
func (s *RuleSet) save() error {
	b, err := json.MarshalIndent(projectFile{Allow: s.Allow, Ask: s.Ask, Deny: s.Deny}, "", "  ")
	if err != nil {
		return err
	}
	return writeRuleFile(s.Path, b)
}

func writeRuleFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".regulator-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(bytes.TrimRight(b, "\n"), '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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
