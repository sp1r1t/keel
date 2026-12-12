package main

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"keel/checks"
	"keel/complexity"
)

// The quality checks of a run, outside the agents: the tool check before any worker starts, and the
// second look at a group's files at its gate. Both run in the factory floor, where the workers' checks
// ran, through the sandbox's host client. See design/quality-checks.md.

// planFiles are the files the steps still to do will write, relative to the worktree.
func (r *planRun) planFiles(complete map[string]bool) []string {
	seen := map[string]bool{}
	var files []string
	for step, fs := range r.files {
		if complete[step] {
			continue
		}
		for _, f := range fs {
			if !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	sort.Strings(files)
	return files
}

// preflightChecks refuses to start a run whose files have a quality check that cannot run in the
// factory floor: a missing tool would otherwise surface in the middle of the run, or not at all.
func (r *planRun) preflightChecks(ctx context.Context, files []string) error {
	if len(files) == 0 {
		return nil
	}
	p, err := r.pool()
	if err != nil {
		return err
	}
	code, out, err := p.Exec(ctx, append([]string{"host", "check", "--preflight"}, files...), 0)
	if err != nil {
		return err
	}
	switch code {
	case 0:
		r.logf("quality checks: every check the plan's files need can run")
		return nil
	case checks.ExitUnchecked:
		return fmt.Errorf("the run did not start: %s\nInstall what is missing in the sandbox image (image/Dockerfile, then make keel-image), add a formatter (keel checks add <id> --format ...), or change the checks (keel checks edit)", strings.TrimSpace(out))
	}
	return fmt.Errorf("the run did not start: the tool check of the quality checks failed (exit %d). Is the sandbox image older than keel? Run make keel-image.\n%s", code, lastLines(out, 15))
}

// errUnchecked is a gate whose quality checks could not run: no agent can repair that.
type errUnchecked struct{ out string }

func (e errUnchecked) Error() string {
	return "quality checks could not run at the gate, so the group's files are unchecked; the run stops because no agent can fix this:\n" + e.out
}

// gateChecks runs every quality check again on the files the group changed, as a program. It finds
// what the workers' hooks could not check, and files written without the edit tools. It returns the
// output and whether the checks passed; an errUnchecked when one could not run.
func (r *planRun) gateChecks(ctx context.Context) (string, bool, error) {
	files := dirtyFiles(r.worktree)
	if len(files) == 0 {
		return "", true, nil
	}
	p, err := r.pool()
	if err != nil {
		return "", false, err
	}
	code, out, err := p.Exec(ctx, append([]string{"host", "check"}, files...), 0)
	if err != nil {
		return "", false, err
	}
	switch code {
	case 0:
		return "", true, nil
	case checks.ExitUnchecked:
		return "", false, errUnchecked{strings.TrimSpace(out)}
	}
	return out, false, nil
}

// allowances lists the keel:allow-complexity comments the run added, for the report: each is a
// function exempt from the code health standard, so each deserves a look in review.
func (r *planRun) allowances() []string { return allowancesIn(r.worktree, r.base) }

// allowancesIn lists the keel:allow-complexity comments added in worktree since base.
func allowancesIn(worktree, base string) []string {
	if base == "" {
		return nil
	}
	diff, err := gitIn(worktree, "diff", "--no-ext-diff", "--no-color", "-U0", base, "--", ".", ":!.keel")
	if err != nil {
		return nil
	}
	var out []string
	file := ""
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ b/"):
			file = strings.TrimPrefix(l, "+++ b/")
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") && strings.Contains(l, complexity.Marker):
			reason := strings.TrimSpace(l[strings.Index(l, complexity.Marker)+len(complexity.Marker):])
			out = append(out, fmt.Sprintf("%s: %s", file, reason))
		}
	}
	return out
}
