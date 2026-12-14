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

const Usage = `host deadcode: find Go functions that the changes since HEAD left unused

  host deadcode [<file>...]   dead functions that are new since HEAD, in the module of this folder
  host deadcode --all         every dead function
  host deadcode --doctor      whether the analysis can run here

A function is dead when no main and no test can reach it. The whole module is analysed, so a
function that a change left without its last caller counts wherever it is. A function that was
already dead at the last commit does not. The files only decide whether there is Go code to
look at: without a .go file among them there is nothing to do.
`

// IsCommand reports whether a check's command is this one: host deadcode ...
func IsCommand(argv []string) bool {
	return len(argv) > 1 && filepath.Base(argv[0]) == "host" && argv[1] == "deadcode"
}

const hint = `How to fix: remove the function. Code that nothing calls goes, however it came about: a
function the change no longer calls, or one written for later. If something should call it,
the change is missing that call; if only a test should, the test is the caller.
`

// Main runs the command in dir and returns its exit code.
func Main(dir string, args []string, w io.Writer) int {
	all, doctor, goFiles := false, false, 0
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
		case strings.HasSuffix(a, ".go"):
			goFiles++
		}
	}
	if doctor {
		if err := Available(); err != nil {
			fmt.Fprintf(w, "  go         missing: %v\n", err)
			return ExitUnavailable
		}
		fmt.Fprintln(w, "  go         ok")
		return 0
	}
	if len(args) > 0 && goFiles == 0 && !all {
		return 0 // no Go code changed
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		fmt.Fprintf(w, "no go.mod in %s, so there is no Go module to analyse\n", dir)
		return ExitUnavailable
	}
	var dead []Func
	var err error
	if all {
		dead, err = Analyze(dir)
	} else {
		dead, err = New(dir)
	}
	switch {
	case errors.Is(err, errBuild):
		fmt.Fprintln(w, err)
		return ExitFindings
	case err != nil:
		fmt.Fprintf(w, "%s\n", strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
		return ExitUnavailable
	case len(dead) == 0:
		return 0
	}
	for _, f := range dead {
		fmt.Fprintln(w, f)
	}
	if !all {
		fmt.Fprint(w, hint)
	}
	return ExitFindings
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
		if err := Available(); err != nil {
			return []string{"deadcode needs go: " + err.Error()}, true
		}
		return nil, true
	}
}
