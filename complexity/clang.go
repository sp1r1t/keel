package complexity

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// clangTidy measures cognitive complexity of C and C++ with clang-tidy's
// readability-function-cognitive-complexity check, one file at a time, without a compilation
// database: a missing header lowers the precision for code that uses it, but does not stop the
// measure. clang-tidy names a function at the line of its name and leaves out functions of
// complexity 0; where a function ends is found by matching its braces. Lines, parameters and nesting
// of C come from lizard.
type clangTidy struct{}

var clangExts = map[string]bool{".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".hh": true}

func (clangTidy) Name() string            { return "clang-tidy" }
func (clangTidy) Handles(ext string) bool { return clangExts[ext] }
func (clangTidy) Provides() []Metric      { return []Metric{Cognitive} }

func (clangTidy) Available() error {
	if _, err := exec.LookPath("clang-tidy"); err != nil {
		return errors.New("the clang-tidy command is not installed")
	}
	return nil
}

var clangLine = regexp.MustCompile(`^(.*):(\d+):\d+: warning: function '([^']+)' has cognitive complexity of (\d+) `)

func (clangTidy) Measure(path, dir string) ([]Function, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	args := []string{"-checks=-*,readability-function-cognitive-complexity",
		"-config={CheckOptions: {readability-function-cognitive-complexity.Threshold: 0, readability-function-cognitive-complexity.DescribeBasicIncrements: false}}",
		path, "--"}
	if dir != "" {
		args = append(args, "-I"+dir)
	}
	var out bytes.Buffer
	cmd := exec.Command("clang-tidy", args...)
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run() // exits non-zero on compiler errors such as a missing header; the measures still come
	var fns []Function
	for _, l := range strings.Split(out.String(), "\n") {
		m := clangLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		line, _ := strconv.Atoi(m[2])
		v, _ := strconv.Atoi(m[4])
		fns = append(fns, Function{Name: m[3], Start: line, End: braceEnd(src, line), Metrics: map[Metric]int{Cognitive: v}})
	}
	var ee *exec.ExitError
	if runErr != nil && !errors.As(runErr, &ee) {
		return nil, runErr // it did not start
	}
	return fns, nil
}

// braceEnd finds the line of the brace that closes the body of the function whose name is on line
// start, skipping comments, strings and character literals. Without a body it returns start.
func braceEnd(src []byte, start int) int {
	line, i := 1, 0
	for i < len(src) && line < start {
		if src[i] == '\n' {
			line++
		}
		i++
	}
	depth, parens := 0, 0
	for ; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\n':
			line++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			line++
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			for i += 2; i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/'); i++ {
				if src[i] == '\n' {
					line++
				}
			}
			i++
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case c == '(':
			parens++
		case c == ')':
			parens--
		case c == ';' && depth == 0 && parens == 0:
			return start // a declaration, no body
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return line
			}
		}
	}
	return start
}
