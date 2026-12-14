// Package duplication is Keel's duplication capability: it finds copies of code, renamed variables
// included, that an agent's change created, with jscpd (MIT, a single native program). A copy that
// was there at the last commit is not the agent's, even when it edits that code. See
// design/capabilities.md.
package duplication

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"keel/checks"
)

const (
	ExitFindings    = 1
	ExitUsage       = 2
	ExitUnavailable = checks.ExitUnchecked
	// DefaultMinTokens is the smallest copy that counts: jscpd's own default, about five lines.
	DefaultMinTokens = 50
)

const Usage = `host duplication: find copies of code that the changes since HEAD created

  host duplication [--min-tokens N] <file>...   copies that involve these files and are new
  host duplication --doctor                     whether jscpd is here

The whole project is scanned (what .gitignore leaves out is skipped), so a copy of code in
another file counts. A copy with renamed variables counts. A copy that was already there at the
last commit does not, even when a changed file holds it. --min-tokens is the smallest copy that
counts (default 50, about five lines).
`

// IsCommand reports whether a check's command is this one: host duplication ...
func IsCommand(argv []string) bool {
	return len(argv) > 1 && filepath.Base(argv[0]) == "host" && argv[1] == "duplication"
}

// Side is one of the two places of a copy.
type Side struct {
	Name       string `json:"name"`
	Start, End int
}

// Clone is one copy jscpd found.
type Clone struct {
	A, B   Side
	Lines  int
	Tokens int
	Kind   string // exact, renamed, ...
	New    bool   // not in HEAD
}

func (c Clone) String() string {
	how := ""
	if c.Kind == "renamed" {
		how = ", with renamed names"
	}
	return fmt.Sprintf("%s:%d-%d is a copy of %s:%d-%d (%d lines%s)", c.A.Name, c.A.Start, c.A.End, c.B.Name, c.B.Start, c.B.End, c.Lines, how)
}

// Available says nil when jscpd can run here, or what is missing.
func Available() error {
	if _, err := exec.LookPath("jscpd"); err != nil {
		return errors.New("the jscpd command is not installed")
	}
	var errb bytes.Buffer
	cmd := exec.Command("jscpd", "--version")
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the jscpd command does not run: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// errUnavailable marks an error that means the check could not run here.
var errUnavailable = errors.New("duplication cannot be checked here")

// Scan runs jscpd over the project in dir and returns every copy it finds, each marked new or not.
func Scan(dir string, minTokens int) ([]Clone, error) {
	if err := Available(); err != nil {
		return nil, fmt.Errorf("%w: %v", errUnavailable, err)
	}
	out, err := os.MkdirTemp("", "keel-jscpd-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(out)
	common := []string{"--min-tokens", strconv.Itoa(minTokens), "--ignore-identifiers", "--no-tips"}
	args := append(common, "--reporters", "json", "--output", out)
	baseline := hasHead(dir)
	if baseline {
		// jscpd's own --baseline-from-ref checks HEAD out as a git worktree, which writes into the
		// repository's .git, and that is read-only in a sandbox. So HEAD is exported into a temporary
		// folder, which only reads .git, and its clones become the baseline file.
		base := filepath.Join(out, "head")
		if err := exportHead(dir, base); err != nil {
			return nil, fmt.Errorf("%w: %v", errUnavailable, err)
		}
		file := filepath.Join(out, "baseline.json")
		if err := jscpd(base, append(common, "--baseline", file, "--update-baseline", "--reporters", "silent")); err != nil {
			return nil, err
		}
		args = append(args, "--baseline", file)
	}
	if err := jscpd(dir, args); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(out, "jscpd-report.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: jscpd wrote no report: %v", errUnavailable, err)
	}
	return parse(b, baseline)
}

// jscpd scans the folder dir.
func jscpd(dir string, args []string) error {
	var errb bytes.Buffer
	cmd := exec.Command("jscpd", append(args, ".")...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, io.Discard, &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: jscpd failed: %v: %s", errUnavailable, err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// exportHead writes the files of dir as HEAD has them into to, without writing to the repository.
func exportHead(dir, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	var archive, errb bytes.Buffer
	git := exec.Command("git", "archive", "--format=tar", "HEAD:./")
	git.Dir, git.Stdout, git.Stderr = dir, &archive, &errb
	if err := git.Run(); err != nil {
		return fmt.Errorf("git archive of HEAD failed: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	errb.Reset()
	tar := exec.Command("tar", "-x", "-C", to)
	tar.Stdin, tar.Stderr = &archive, &errb
	if err := tar.Run(); err != nil {
		return fmt.Errorf("unpacking HEAD failed: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}

func hasHead(dir string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD").Run() == nil
}

// parse reads jscpd's JSON report. Without a HEAD to compare with, every copy is new.
func parse(b []byte, baseline bool) ([]Clone, error) {
	type loc struct {
		Line int `json:"line"`
	}
	type side struct {
		Name     string `json:"name"`
		StartLoc loc    `json:"startLoc"`
		EndLoc   loc    `json:"endLoc"`
	}
	var r struct {
		Duplicates []struct {
			First  side   `json:"firstFile"`
			Second side   `json:"secondFile"`
			Lines  int    `json:"lines"`
			Tokens int    `json:"tokens"`
			Kind   string `json:"kind"`
			IsNew  *bool  `json:"isNew"`
		} `json:"duplicates"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%w: jscpd's report: %v", errUnavailable, err)
	}
	var cs []Clone
	for _, d := range r.Duplicates {
		isNew := !baseline || d.IsNew == nil || *d.IsNew
		cs = append(cs, Clone{
			A:     Side{filepath.ToSlash(d.First.Name), d.First.StartLoc.Line, d.First.EndLoc.Line},
			B:     Side{filepath.ToSlash(d.Second.Name), d.Second.StartLoc.Line, d.Second.EndLoc.Line},
			Lines: d.Lines, Tokens: d.Tokens, Kind: d.Kind, New: isNew,
		})
	}
	return cs, nil
}

// Findings are the new copies that involve one of files (relative to the project), with the side in
// one of files first.
func Findings(clones []Clone, files []string) []Clone {
	want := map[string]bool{}
	for _, f := range files {
		want[filepath.ToSlash(filepath.Clean(f))] = true
	}
	var found []Clone
	for _, c := range clones {
		switch {
		case !c.New:
		case want[c.A.Name]:
			found = append(found, c)
		case want[c.B.Name]:
			c.A, c.B = c.B, c.A
			found = append(found, c)
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].A.Name != found[j].A.Name {
			return found[i].A.Name < found[j].A.Name
		}
		return found[i].A.Start < found[j].A.Start
	})
	return found
}

const hint = `How to fix: move the shared code into one function, or one type, and call it from every place
that needs it. If the two places only look alike and will change for different reasons, make
them differ in what they do, not in their names.
`

// Main runs the command in dir and returns its exit code.
func Main(dir string, args []string, w io.Writer) int {
	minTokens, doctor := DefaultMinTokens, false
	var files []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--doctor":
			doctor = true
		case a == "-h" || a == "--help":
			fmt.Fprint(w, Usage)
			return 0
		case a == "--min-tokens" || strings.HasPrefix(a, "--min-tokens="):
			v, ok := strings.CutPrefix(a, "--min-tokens=")
			if !ok {
				if i+1 >= len(args) {
					fmt.Fprintln(w, "host duplication: --min-tokens needs a number")
					return ExitUsage
				}
				i++
				v = args[i]
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				fmt.Fprintln(w, "host duplication: --min-tokens needs a positive number")
				return ExitUsage
			}
			minTokens = n
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(w, "host duplication: unknown option %s\n\n%s", a, Usage)
			return ExitUsage
		default:
			files = append(files, a)
		}
	}
	if doctor {
		if err := Available(); err != nil {
			fmt.Fprintf(w, "  jscpd      missing: %v\n", err)
			return ExitUnavailable
		}
		fmt.Fprintln(w, "  jscpd      ok")
		return 0
	}
	if len(files) == 0 {
		fmt.Fprint(w, Usage)
		return ExitUsage
	}
	var rels []string
	for _, f := range files {
		if filepath.IsAbs(f) {
			if r, err := filepath.Rel(dir, f); err == nil && !strings.HasPrefix(r, "..") {
				f = r
			}
		}
		rels = append(rels, f)
	}
	clones, err := Scan(dir, minTokens)
	if err != nil {
		fmt.Fprintf(w, "could not run: %s\n", strings.TrimPrefix(err.Error(), errUnavailable.Error()+": "))
		return ExitUnavailable
	}
	found := Findings(clones, rels)
	if len(found) == 0 {
		return 0
	}
	for _, c := range found {
		fmt.Fprintln(w, c)
	}
	fmt.Fprint(w, hint)
	return ExitFindings
}

// Register lets the checks runner run "host duplication" in this program and lets the tool check
// before a run ask whether jscpd is here, after the commands registered before it.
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
			return []string{"duplication needs jscpd: " + err.Error()}, true
		}
		return nil, true
	}
}
