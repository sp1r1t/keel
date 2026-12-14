package complexity

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repo makes a git work tree with the files committed, then writes the changes on top.
func repo(t *testing.T, committed, changed map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(files map[string]string) {
		for name, body := range files {
			p := filepath.Join(dir, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	run("init", "-q")
	write(committed)
	run("add", "-A")
	run("commit", "-q", "--allow-empty", "-m", "base")
	write(changed)
	return dir
}

// nested is a Go function whose cognitive complexity grows with depth: depth 4 gives 1+2+3+4 = 10.
func nested(name string, depth int) string {
	var b strings.Builder
	b.WriteString("func " + name + "(x int) int {\n")
	for i := 0; i < depth; i++ {
		b.WriteString(strings.Repeat("\t", i+1) + "if x > " + string(rune('0'+i)) + " {\n")
	}
	b.WriteString(strings.Repeat("\t", depth+1) + "return x\n")
	for i := depth; i > 0; i-- {
		b.WriteString(strings.Repeat("\t", i) + "}\n")
	}
	b.WriteString("\treturn 0\n}\n")
	return b.String()
}

var cog = Limits{Cognitive: 10}

func check(t *testing.T, dir, rel string, limits Limits, all bool) []Finding {
	t.Helper()
	fs, err := Check(dir, rel, limits, all)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestNewFunctionMustMeetTheStandard(t *testing.T) {
	dir := repo(t, map[string]string{"a.go": "package a\n"}, map[string]string{"a.go": "package a\n\n" + nested("deep", 5)})
	fs := check(t, dir, "a.go", cog, false)
	if len(fs) != 1 || fs[0].Function != "deep" || fs[0].Value != 15 || fs[0].Was != -1 {
		t.Fatalf("want one finding for the new function, got %v", fs)
	}
	if !strings.Contains(fs[0].String(), "new function") {
		t.Fatal(fs[0].String())
	}
}

func TestUntrackedFileIsNewInFull(t *testing.T) {
	dir := repo(t, nil, map[string]string{"b.go": "package a\n\n" + nested("deep", 5)})
	if fs := check(t, dir, "b.go", cog, false); len(fs) != 1 {
		t.Fatalf("got %v", fs)
	}
}

func TestUnchangedFunctionIsNotLookedAt(t *testing.T) {
	base := "package a\n\n" + nested("old", 6) + "\nfunc small() int { return 1 }\n"
	dir := repo(t, map[string]string{"a.go": base}, map[string]string{"a.go": strings.Replace(base, "return 1", "return 2", 1)})
	if fs := check(t, dir, "a.go", cog, false); len(fs) != 0 {
		t.Fatalf("an old function above the standard was not touched, got %v", fs)
	}
	if fs := check(t, dir, "a.go", cog, true); len(fs) != 1 || fs[0].Was != notCompared {
		t.Fatalf("--all reports every function over the standard, got %v", fs)
	}
}

func TestChangedFunctionWithinMustStayWithin(t *testing.T) {
	dir := repo(t, map[string]string{"a.go": "package a\n\n" + nested("f", 3)}, map[string]string{"a.go": "package a\n\n" + nested("f", 5)})
	fs := check(t, dir, "a.go", cog, false)
	if len(fs) != 1 || fs[0].Was != 6 || fs[0].Value != 15 {
		t.Fatalf("got %v", fs)
	}
}

func TestAboveTheStandardMayNotGetWorse(t *testing.T) {
	dir := repo(t, map[string]string{"a.go": "package a\n\n" + nested("f", 5)}, map[string]string{"a.go": "package a\n\n" + nested("f", 6)})
	fs := check(t, dir, "a.go", cog, false)
	if len(fs) != 1 || fs[0].Was != 15 || fs[0].Value != 21 || !strings.Contains(fs[0].String(), "may not get worse") {
		t.Fatalf("got %v", fs)
	}
}

func TestAboveTheStandardNotWorsePasses(t *testing.T) {
	before := "package a\n\n" + nested("f", 5)
	after := strings.Replace(before, "return x\n", "return x + 1\n", 1) // a change, same complexity
	dir := repo(t, map[string]string{"a.go": before}, map[string]string{"a.go": after})
	if fs := check(t, dir, "a.go", cog, false); len(fs) != 0 {
		t.Fatalf("got %v", fs)
	}
	better := "package a\n\n" + nested("f", 4) // 10: within the standard again
	dir = repo(t, map[string]string{"a.go": before}, map[string]string{"a.go": better})
	if fs := check(t, dir, "a.go", cog, false); len(fs) != 0 {
		t.Fatalf("got %v", fs)
	}
}

func TestRemovedLinesCountAsAChange(t *testing.T) {
	before := "package a\n\n" + nested("f", 5)
	after := strings.Replace(before, "\treturn 0\n", "", 1)
	dir := repo(t, map[string]string{"a.go": before}, map[string]string{"a.go": after})
	ranges, _, err := changes(dir, "a.go")
	if err != nil || len(ranges) != 1 {
		t.Fatalf("ranges %v, %v", ranges, err)
	}
}

func TestAllowanceNeedsAReason(t *testing.T) {
	body := nested("deep", 5)
	dir := repo(t, nil, map[string]string{"a.go": "package a\n\n// keel:allow-complexity a table of cases, read top to bottom\n" + body})
	fs := check(t, dir, "a.go", cog, false)
	if len(fs) != 1 || !fs[0].Allowed || fs[0].Reason != "a table of cases, read top to bottom" {
		t.Fatalf("got %v", fs)
	}
	dir = repo(t, nil, map[string]string{"a.go": "package a\n\n// keel:allow-complexity\n" + body})
	if fs := check(t, dir, "a.go", cog, false); len(fs) != 1 || fs[0].Allowed {
		t.Fatalf("an allowance without a reason does not count, got %v", fs)
	}
}

func TestGoMetrics(t *testing.T) {
	src := `package a

type T[K any] struct{}

// m has a receiver, which is not a parameter.
func (t *T[K]) m(a, b int, c string) {
	for i := 0; i < a; i++ {
		switch {
		case i > b:
			go func() {
				if c == "" {
					return
				}
			}()
		}
	}
	if a > 0 {
	} else if b > 0 {
	}
}
`
	dir := repo(t, nil, map[string]string{"a.go": src})
	fns, err := goAdapter{}.Measure(filepath.Join(dir, "a.go"), "")
	if err != nil || len(fns) != 1 {
		t.Fatal(fns, err)
	}
	f := fns[0]
	if f.Name != "T.m" || f.Metrics[Params] != 3 || f.Metrics[Nesting] != 4 || f.Metrics[Lines] != 15 {
		t.Fatalf("got %s %v", f.Name, f.Metrics)
	}
}

func TestDoesNotParseIsAFindingNotUnavailable(t *testing.T) {
	dir := repo(t, nil, map[string]string{"a.go": "package a\nfunc {\n"})
	_, err := Check(dir, "a.go", cog, false)
	if err == nil || strings.Contains(err.Error(), ErrUnavailable.Error()) {
		t.Fatal(err)
	}
}

func TestMissingToolIsUnavailable(t *testing.T) {
	dir := repo(t, nil, map[string]string{"a.c": "int f(void) { return 0; }\n"})
	t.Setenv("PATH", t.TempDir())
	if _, err := Check(dir, "a.c", Limits{Cyclomatic: 10, Lines: 60}, false); err == nil || !strings.Contains(err.Error(), ErrUnavailable.Error()) {
		t.Fatal(err)
	}
	if p := Doctor([]string{".c", ".go", ".md"}, Limits{Cognitive: 10, Cyclomatic: 10}); len(p) != 1 || !strings.Contains(p[0], ".c files need lizard for cognitive") {
		t.Fatal(p)
	}
}

func TestCWithLizard(t *testing.T) {
	if _, err := exec.LookPath("lizard"); err != nil {
		t.Skip("lizard is not installed")
	}
	before := "int deep(int a, int b) {\n\tif (a) {\n\t\tfor (;;) {\n\t\t\tif (b) { return 1; }\n\t\t}\n\t}\n\treturn 0;\n}\n\nint small(void) { return 0; }\n"
	after := strings.Replace(before, "\t\t\tif (b) { return 1; }", "\t\t\tif (b) { if (a > b) { return 2; } return 1; }", 1)
	dir := repo(t, map[string]string{"a.c": before}, map[string]string{"a.c": after})
	fs := check(t, dir, "a.c", Limits{Cognitive: 1, Cyclomatic: 4, Nesting: 3}, false)
	var got []string
	for _, f := range fs {
		got = append(got, f.String())
	}
	// Cognitive: if 1, for 2, if 3, and the new if 4, so 6 before and 10 after. Cyclomatic is not
	// measured, because lizard knows cognitive complexity.
	if len(fs) != 2 || fs[0].Function != "deep" || fs[0].Metric != Cognitive || fs[0].Value != 10 || fs[0].Was != 6 || fs[1].Metric != Nesting {
		t.Fatalf("want cognitive 10 (was 6) and nesting for deep, got %v", got)
	}
}

// Python and TypeScript get cognitive complexity from lizard, with the same numbers as Sonar's rule:
// each branch costs 1 more for each level it is nested in.
func TestCognitiveForPythonAndTypeScript(t *testing.T) {
	if _, err := exec.LookPath("lizard"); err != nil {
		t.Skip("lizard is not installed")
	}
	files := map[string]string{
		"a.py": "def f(items, limit):\n    for i in items:\n        if i > limit:\n            if i % 2:\n                return i\n    return 0\n",
		"a.ts": "function f(items: number[], limit: number): number {\n  for (const i of items) {\n    if (i > limit) {\n      if (i % 2) {\n        return i;\n      }\n    }\n  }\n  return 0;\n}\n",
	}
	dir := repo(t, nil, files)
	for name := range files {
		fs := check(t, dir, name, Limits{Cognitive: 5}, false)
		if len(fs) != 1 || fs[0].Metric != Cognitive || fs[0].Value != 6 {
			t.Fatalf("%s: want cognitive 6 (for 1, if 2, if 3), got %v", name, fs)
		}
	}
}

func TestCyclomaticOnlyWhereNoCognitive(t *testing.T) {
	p, err := planFor(".go", Limits{Cognitive: 10, Cyclomatic: 10})
	if err != nil {
		t.Fatal(err)
	}
	for a, ms := range p {
		for _, m := range ms {
			if m == Cyclomatic {
				t.Fatalf("%s measures cyclomatic for Go", a.Name())
			}
		}
	}
}

func TestParseLimits(t *testing.T) {
	l, rest, err := ParseLimits([]string{"--cognitive", "12", "--lines=40", "--all", "x.go"})
	if err != nil || l[Cognitive] != 12 || l[Lines] != 40 || len(l) != 2 || strings.Join(rest, " ") != "--all x.go" {
		t.Fatal(l, rest, err)
	}
	if _, _, err := ParseLimits([]string{"--nesting", "x"}); err == nil {
		t.Fatal("want an error")
	}
}

func TestMainExitCodes(t *testing.T) {
	dir := repo(t, nil, map[string]string{"a.go": "package a\n\n" + nested("deep", 5), "b.go": "package a\n\nfunc ok() {}\n"})
	var out strings.Builder
	if code := Main(dir, []string{"--cognitive", "10", "a.go"}, &out, ""); code != ExitFindings || !strings.Contains(out.String(), "How to fix") {
		t.Fatal(code, out.String())
	}
	out.Reset()
	if code := Main(dir, []string{"--cognitive", "10", "b.go"}, &out, ""); code != 0 || out.Len() != 0 {
		t.Fatal(code, out.String())
	}
	t.Setenv("PATH", t.TempDir())
	os.WriteFile(filepath.Join(dir, "c.c"), []byte("int f(void) { return 0; }\n"), 0o644)
	out.Reset()
	if code := Main(dir, []string{"--cyclomatic", "10", "c.c"}, &out, ""); code != ExitUnavailable {
		t.Fatal(code, out.String())
	}
}

// A lizard that is installed but cannot start, as in a sandbox that may not read its files, is a
// missing tool: the check is unchecked, never a file that does not parse.
func TestLizardThatCannotStartIsUnavailable(t *testing.T) {
	dir := repo(t, nil, map[string]string{"a.c": "int f(void) { return 0; }\n"})
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "lizard"), []byte("#!/bin/sh\necho 'Permission denied' >&2\nexit 126\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	if err := (lizard{}).Available(); err == nil || !strings.Contains(err.Error(), "does not run") {
		t.Fatal(err)
	}
	_, err := Check(dir, "a.c", Limits{Cyclomatic: 10, Lines: 60}, false)
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "does not parse") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := runCheck(dir, []string{"a.c"}, Limits{Cyclomatic: 10, Lines: 60}, false, &out); code != ExitUnavailable {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

// A function over the line limit gets told not to squeeze: in a trial, three of three agents joined
// a multi-line call into one long line to get a function from 61 back to 60 lines.
func TestLinesHintSaysSplitNotSqueeze(t *testing.T) {
	h := hints([]Finding{{File: "a.js", Function: "f", Metric: Lines, Value: 61, Limit: 60, Was: 60}})
	for _, want := range []string{"split the function", "Do not join lines", "120 characters"} {
		if !strings.Contains(h, want) {
			t.Fatalf("hint lacks %q:\n%s", want, h)
		}
	}
}
