package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The allow list grows from real runs: a command an agent was refused because no rule allowed it is
// recorded as a pattern, and the run report offers one line that allows them all.

// unruled returns the patterns of an agent's refused shell commands that no rule decided.
func (r *planRun) unruled(res *WorkerResult) []string {
	if res == nil || len(res.RefusedSh) == 0 {
		return nil
	}
	ctx := Context{Role: roleWorker}
	ctx.Global, _ = loadGlobalRules()
	ctx.Project, _ = loadProjectRules(r.worktree)
	return unruledPatterns(res.RefusedSh, ctx)
}

var plainWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// unruledPatterns returns, for each command of the lines that no rule matched, a rule pattern: the
// program, and its first argument when that reads like a subcommand (go get, npx tool).
func unruledPatterns(lines []string, ctx Context) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range lines {
		for _, st := range Regulate(line, ctx).Steps {
			if st.RuleID != "" || len(st.Cmd.Words) == 0 || st.Cmd.Dynamic[0] {
				continue
			}
			p := st.Cmd.Words[0]
			if len(st.Cmd.Words) > 1 && !st.Cmd.Dynamic[1] && plainWord.MatchString(st.Cmd.Words[1]) {
				p += " " + st.Cmd.Words[1]
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// mergeUnruled adds patterns to a sorted list without repeats.
func mergeUnruled(list, add []string) []string {
	for _, p := range add {
		if !hasString(list, p) {
			list = append(list, p)
		}
	}
	sort.Strings(list)
	return list
}

// allowLine is the one command that allows every pattern in the project.
func allowLine(patterns []string, project string) string {
	var parts []string
	for _, p := range patterns {
		parts = append(parts, fmt.Sprintf("keel regulate add allow %q --project %s", p, project))
	}
	return strings.Join(parts, " && ")
}
