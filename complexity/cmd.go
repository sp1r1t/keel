package complexity

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"keel/checks"
)

// Exit codes of the complexity command. Unavailable is the checks runner's code for "this check
// could not run", which never counts as passed.
const (
	ExitFindings    = 1
	ExitUsage       = 2
	ExitUnavailable = checks.ExitUnchecked
)

const Usage = `host complexity: hold changed functions to the project's code health standard

  host complexity [<limits>] <file>...        check the functions changed since HEAD
  host complexity [<limits>] --all <file>...  report every function over the standard
  host complexity [<limits>] --doctor [<file>...]  what is missing to measure these files

Limits (a metric left out is not checked; with none, the project's complexity check decides,
else cognitive 15, cyclomatic 10, lines 100, params 6, nesting 3):
  --cognitive N   cognitive complexity (Go with gocognit, the other languages with lizard)
  --cyclomatic N  cyclomatic complexity, a switch counted once (lizard); measured only where
                  --cognitive is not given
  --lines N       lines of code of a function
  --params N      parameters of a function
  --nesting N     deepest nesting of control structures

Rules: a new function must be within the standard; a changed function that was within it must
stay within it; a changed function that was above it must not get worse. A comment
"keel:allow-complexity <reason>" right above a function exempts it; the run report lists them.
Exit: 0 clean, 1 findings, 125 a tool is missing, so nothing was measured.
`

// ParseLimits reads the limit flags from args and returns the limits (nil when args name none) and
// the other arguments.
func ParseLimits(args []string) (Limits, []string, error) {
	var l Limits
	var rest []string
	for i := 0; i < len(args); i++ {
		name, val, hasVal := strings.Cut(strings.TrimPrefix(args[i], "--"), "=")
		m := Metric(name)
		if !strings.HasPrefix(args[i], "--") || !known(m) {
			rest = append(rest, args[i])
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("--%s needs a number", name)
			}
			i++
			val = args[i]
		}
		n, err := strconv.Atoi(val)
		if err != nil || n < 0 {
			return nil, nil, fmt.Errorf("--%s needs a number, not %q", name, val)
		}
		if l == nil {
			l = Limits{}
		}
		l[m] = n
	}
	return l, rest, nil
}

func known(m Metric) bool {
	for _, x := range AllMetrics {
		if x == m {
			return true
		}
	}
	return false
}

// IsCommand reports whether a check's command is this one: host complexity ...
func IsCommand(argv []string) bool {
	return len(argv) > 1 && filepath.Base(argv[0]) == "host" && argv[1] == "complexity"
}

// ProjectLimits are the limits of the first complexity check in the project's checks file found from
// dir upward, then in the shared one; DefaultLimits when there is none.
func ProjectLimits(dir, shared string) Limits {
	var sets []*checks.File
	if f, _, err := checks.FindProject(dir); err == nil && f != nil {
		sets = append(sets, f)
	}
	if shared != "" {
		if f, err := checks.Load(shared); err == nil && f != nil {
			sets = append(sets, f)
		}
	}
	for _, set := range sets {
		for _, c := range set.Checks {
			if IsCommand(c.Run) {
				if l, _, err := ParseLimits(c.Run[2:]); err == nil && l != nil {
					return l
				}
			}
		}
	}
	return DefaultLimits
}

// Main runs the command in dir and returns its exit code. shared is the user's checks file as the
// sandbox sees it, for the limits when args name none.
func Main(dir string, args []string, stdout io.Writer, shared string) int {
	limits, rest, err := ParseLimits(args)
	if err != nil {
		fmt.Fprintln(stdout, "host complexity:", err)
		return ExitUsage
	}
	all, doctor := false, false
	var files []string
	for _, a := range rest {
		switch a {
		case "--all":
			all = true
		case "--doctor":
			doctor = true
		case "-h", "--help":
			fmt.Fprint(stdout, Usage)
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stdout, "host complexity: unknown option %s\n\n%s", a, Usage)
				return ExitUsage
			}
			files = append(files, a)
		}
	}
	if limits == nil {
		limits = ProjectLimits(dir, shared)
	}
	if doctor {
		return runDoctor(files, limits, stdout)
	}
	if len(files) == 0 {
		fmt.Fprint(stdout, Usage)
		return ExitUsage
	}
	return runCheck(dir, files, limits, all, stdout)
}

func runDoctor(files []string, limits Limits, w io.Writer) int {
	exts := []string{".go", ".c", ".h", ".js", ".ts", ".py", ".kt", ".rs"}
	if len(files) > 0 {
		exts = nil
		for _, f := range files {
			exts = append(exts, Ext(f))
		}
	}
	fmt.Fprintf(w, "standard: %s\n", limits)
	for _, a := range Adapters {
		if err := a.Available(); err != nil {
			fmt.Fprintf(w, "  %-10s missing: %v\n", a.Name(), err)
		} else {
			fmt.Fprintf(w, "  %-10s ok\n", a.Name())
		}
	}
	if problems := Doctor(exts, limits); len(problems) > 0 {
		fmt.Fprintf(w, "cannot measure:\n  %s\n", strings.Join(problems, "\n  "))
		return ExitUnavailable
	}
	return 0
}

func runCheck(dir string, files []string, limits Limits, all bool, w io.Writer) int {
	var found, allowed []Finding
	var broken, missing []string
	for _, f := range files {
		rel := f
		if filepath.IsAbs(f) {
			if r, err := filepath.Rel(dir, f); err == nil && !strings.HasPrefix(r, "..") {
				rel = r
			}
		}
		fs, err := Check(dir, rel, limits, all)
		switch {
		case errors.Is(err, ErrUnavailable):
			missing = append(missing, strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
			continue
		case errors.Is(err, os.ErrNotExist):
			continue // deleted: nothing to measure
		case err != nil:
			broken = append(broken, err.Error())
			continue
		}
		for _, x := range fs {
			if x.Allowed {
				allowed = append(allowed, x)
			} else {
				found = append(found, x)
			}
		}
	}
	for _, b := range broken {
		fmt.Fprintln(w, b)
	}
	for _, f := range found {
		fmt.Fprintln(w, f)
	}
	if all {
		for _, f := range allowed {
			fmt.Fprintf(w, "%s (allowed: %s)\n", f, f.Reason)
		}
	}
	if len(found) > 0 && !all {
		fmt.Fprint(w, hints(found))
	}
	if len(missing) > 0 {
		fmt.Fprintf(w, "a tool is missing: %s\n", strings.Join(dedupe(missing), "; "))
	}
	switch {
	case len(found) > 0 || len(broken) > 0:
		return ExitFindings
	case len(missing) > 0:
		return ExitUnavailable
	}
	return 0
}

var hintText = map[Metric]string{
	Cognitive:  "return early instead of nesting, give the body of a loop or a branch its own named function, replace a chain of cases with a table",
	Cyclomatic: "return early, give branches their own named functions, replace a chain of cases with a table",
	Lines:      "split the function into steps that each have a name. Do not join lines or put more on one line to get under the limit: a line is at most 120 characters, and a function squeezed that way is still too long",
	Params:     "group parameters that travel together into a struct",
	Nesting:    "return early, use continue in loops, move the inner block into its own function",
}

func hints(found []Finding) string {
	var b strings.Builder
	seen := map[Metric]bool{}
	b.WriteString("\nHow to fix:\n")
	for _, f := range found {
		if !seen[f.Metric] {
			seen[f.Metric] = true
			fmt.Fprintf(&b, "- %s: %s.\n", f.Metric, hintText[f.Metric])
		}
	}
	for _, f := range found {
		if f.Was > f.Limit {
			b.WriteString("- A function that was above the standard before your change must not get worse. If your task cannot be done without that, and the refactoring is beyond your task, do not refactor: report the function and its score as a blocker.\n")
			break
		}
	}
	return b.String()
}
