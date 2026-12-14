package deadcode

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"keel/checks"
)

const (
	ExitFindings    = 1
	ExitUsage       = 2
	ExitUnavailable = checks.ExitUnchecked
)

const Usage = `host deadcode: find code that the changes since HEAD left unused

  host deadcode [<file>...]   dead code that is new since HEAD, in the languages of the files
  host deadcode --all         all dead code, in every language the project has
  host deadcode --doctor      which languages can be analysed here

The whole project is analysed, so code that a change left without its last user counts wherever it
is. Code that was already dead at the last commit does not. The files only decide which languages
to analyse: Go (the module in this folder, built into host; dead is what no main and no test can
reach), TypeScript and JavaScript (knip: unused files, exports, types and dependencies) and Python
(vulture; dead is what no code names, decorated code left out) and Kotlin (detekt: unused private
code, parameters, variables and imports).
`

// IsCommand reports whether a check's command is this one: host deadcode ...
func IsCommand(argv []string) bool {
	return len(argv) > 1 && filepath.Base(argv[0]) == "host" && argv[1] == "deadcode"
}

const hint = `How to fix: remove it. Code that nothing uses goes, however it came about: a function the
change no longer calls, an import left over, or code written for later. If something should use it,
the change is missing that call; if only a test should, the test is the user.
`

// Main runs the command in dir and returns its exit code.
func Main(dir string, args []string, w io.Writer) int {
	all, doctor := false, false
	var langs []Lang
	seen := map[string]bool{}
	for _, a := range args {
		switch {
		case a == "--all":
			all = true
		case a == "--doctor":
			doctor = true
		case a == "-h" || a == "--help":
			fmt.Fprint(w, Usage)
			return 0
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(w, "host deadcode: unknown option %s\n\n%s", a, Usage)
			return ExitUsage
		default:
			if l, ok := LangFor(a); ok && !seen[l.Name] {
				seen[l.Name] = true
				langs = append(langs, l)
			}
		}
	}
	if doctor {
		code := 0
		for _, l := range Langs {
			if err := l.Available(); err != nil {
				fmt.Fprintf(w, "  %-24s missing: %v\n", l.Name, err)
				code = ExitUnavailable
			} else {
				fmt.Fprintf(w, "  %-24s ok (%s)\n", l.Name, l.Tool)
			}
		}
		return code
	}
	if all {
		langs = present(dir)
	}
	var found, broken, unchecked, hints []string
	for _, l := range langs {
		var dead []Func
		var err error
		if all {
			dead, err = l.Analyze(dir)
		} else {
			dead, err = New(dir, l)
		}
		switch {
		case errors.Is(err, errBuild):
			broken = append(broken, strings.TrimPrefix(err.Error(), errBuild.Error()+": "))
		case err != nil:
			unchecked = append(unchecked, l.Name+": "+strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
		}
		for _, f := range dead {
			found = append(found, f.String())
		}
		if len(dead) > 0 && l.Hint != "" {
			hints = append(hints, l.Hint)
		}
	}
	for _, s := range append(found, broken...) {
		fmt.Fprintln(w, s)
	}
	if len(found) > 0 && !all {
		fmt.Fprint(w, hint)
		for _, h := range hints {
			fmt.Fprintln(w, h)
		}
	}
	switch {
	case len(found) > 0 || len(broken) > 0:
		for _, u := range unchecked {
			fmt.Fprintln(w, "not analysed: "+u)
		}
		return ExitFindings
	case len(unchecked) > 0:
		fmt.Fprintln(w, strings.Join(unchecked, "\n"))
		return ExitUnavailable
	}
	return 0
}

// present are the languages the project in dir has: Go with a go.mod, Python with a .py file.
func present(dir string) []Lang {
	var out []Lang
	for _, l := range Langs {
		switch l.Name {
		case "Go":
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				out = append(out, l)
			}
		case "TypeScript / JavaScript":
			if exists(filepath.Join(dir, "package.json")) {
				out = append(out, l)
			}
		case "Python", "Kotlin":
			if fs, _ := projectFiles(dir, l.Exts); len(fs) > 0 {
				out = append(out, l)
			}
		default:
			out = append(out, l)
		}
	}
	return out
}

// Register lets the checks runner run "host deadcode" in this program and lets the tool check
// before a run ask whether it can run, after the commands registered before it.
func Register() {
	prevInternal, prevDoctor := checks.Internal, checks.Doctor
	checks.Internal = func(dir string, argv []string) (string, int, bool) {
		if !IsCommand(argv) {
			if prevInternal != nil {
				return prevInternal(dir, argv)
			}
			return "", 0, false
		}
		var b strings.Builder
		code := Main(dir, argv[2:], &b)
		return b.String(), code, true
	}
	checks.Doctor = func(argv []string, exts []string) ([]string, bool) {
		if !IsCommand(argv) {
			if prevDoctor != nil {
				return prevDoctor(argv, exts)
			}
			return nil, false
		}
		var problems []string
		seen := map[string]bool{}
		for _, e := range exts {
			l, ok := LangFor("x" + e)
			if !ok || seen[l.Name] {
				continue
			}
			seen[l.Name] = true
			if err := l.Available(); err != nil {
				problems = append(problems, fmt.Sprintf("dead code in %s needs %s: %v", l.Name, l.Tool, err))
			}
		}
		return problems, true
	}
}
