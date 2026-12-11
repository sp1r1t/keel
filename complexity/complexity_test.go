package complexity

import (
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
	if _, err := Check(dir, "a.c", Limits{Cognitive: 10, Lines: 60}, false); err == nil || !strings.Contains(err.Error(), ErrUnavailable.Error()) {
		t.Fatal(err)
	}
	if p := Doctor([]string{".c", ".go", ".md"}, Limits{Cognitive: 10}); len(p) != 1 || !strings.Contains(p[0], "clang-tidy") {
		t.Fatal(p)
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

func TestC(t *testing.T) {
	for _, tool := range []string{"clang-tidy", "lizard"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	before := "#include \"local.h\"\n\nstatic int\nsmall(void)\n{\n\treturn 0;\n}\n\nint deep(int a, int b) {\n\tif (a) {\n\t\tfor (;;) {\n\t\t\tif (b) { return 1; }\n\t\t}\n\t}\n\treturn 0;\n}\n"
	after := strings.Replace(before, "\t\t\tif (b) { return 1; }", "\t\t\tif (b) { if (a > b) { return 2; } return 1; }", 1)
	dir := repo(t, map[string]string{"a.c": before, "local.h": "#define X 1\n"}, map[string]string{"a.c": after})
	fs := check(t, dir, "a.c", Limits{Cognitive: 6, Nesting: 3}, false)
	var got []string
	for _, f := range fs {
		got = append(got, f.String())
	}
	if len(fs) != 2 {
		t.Fatalf("want cognitive and nesting for deep, got %v", got)
	}
	for _, f := range fs {
		if f.Function != "deep" {
			t.Fatalf("got %v", got)
		}
	}
}

func TestBraceEnd(t *testing.T) {
	src := "int f(void) {\n  char *s = \"}\"; /* } */\n  // }\n  return '}';\n}\nint g(void);\n"
	if e := braceEnd([]byte(src), 1); e != 5 {
		t.Fatal(e)
	}
	if e := braceEnd([]byte(src), 6); e != 6 {
		t.Fatal(e)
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
	if code := Main(dir, []string{"--cognitive", "10", "c.c"}, &out, ""); code != ExitUnavailable {
		t.Fatal(code, out.String())
	}
}
