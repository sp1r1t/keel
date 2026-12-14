package deadcode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"keel/gittest"
)

const gomod = "module example.com/m\n\ngo 1.21\n"

func needGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
}

func names(fs []Func) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Name)
	}
	return strings.Join(s, ",")
}

// A function whose last caller the change removed is new dead code, in a file the change did not touch.
func TestNewFindsFunctionLeftWithoutCaller(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{
		"go.mod":     gomod,
		"main.go":    "package main\n\nfunc main() { helper(); old() }\n",
		"helper.go":  "package main\n\nfunc helper() {}\n",
		"already.go": "package main\n\nfunc old() {}\n\nfunc unused() {}\n",
	}, map[string]string{
		"main.go": "package main\n\nfunc main() { old() }\n",
	})
	dead, err := New(dir, Langs[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := names(dead); got != "helper" {
		t.Fatalf("new dead functions = %q, want helper (unused was dead before)", got)
	}
	if dead[0].File != "helper.go" || dead[0].Line != 3 {
		t.Fatalf("position = %s:%d, want helper.go:3", dead[0].File, dead[0].Line)
	}
	all, err := analyzeGo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(all); got != "unused,helper" {
		t.Fatalf("all dead functions = %q, want unused,helper", got)
	}
}

// A function only a test calls is alive: the test is its caller.
func TestTestIsACaller(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{
			"util.go":      "package main\n\nfunc double(x int) int { return 2 * x }\n",
			"util_test.go": "package main\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif double(2) != 4 {\n\t\tt.Fatal()\n\t}\n}\n",
		})
	dead, err := New(dir, Langs[0])
	if err != nil || len(dead) != 0 {
		t.Fatalf("dead = %v, %v; want none", dead, err)
	}
}

// Code that does not build is a finding the agent can fix, not a check that could not run.
func TestBrokenBuildIsAFinding(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{"main.go": "package main\n\nfunc main() { missing() }\n"})
	var b strings.Builder
	if code := Main(dir, []string{"main.go"}, &b); code != ExitFindings {
		t.Fatalf("exit %d, want %d: %s", code, ExitFindings, b.String())
	}
	if !strings.Contains(b.String(), "does not build") {
		t.Fatalf("output %q does not say the code does not build", b.String())
	}
}

func TestMain(t *testing.T) {
	needGo(t)
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{"extra.go": "package main\n\nfunc later() {}\n"})
	var b strings.Builder
	if code := Main(dir, []string{"extra.go"}, &b); code != ExitFindings {
		t.Fatalf("exit %d, want %d: %s", code, ExitFindings, b.String())
	}
	if !strings.Contains(b.String(), "extra.go:3: later is never called") || !strings.Contains(b.String(), "How to fix") {
		t.Fatalf("output %q lacks the finding or the hint", b.String())
	}
	b.Reset()
	if code := Main(dir, []string{"README.md"}, &b); code != 0 {
		t.Fatalf("without Go files: exit %d, want 0: %s", code, b.String())
	}
	os.Remove(filepath.Join(dir, "go.mod"))
	if code := Main(dir, []string{"extra.go"}, &b); code != ExitUnavailable {
		t.Fatalf("without go.mod: exit %d, want %d", code, ExitUnavailable)
	}
}

// In a sandbox .git is read-only: comparing with HEAD must not write to it.
func TestReadOnlyGit(t *testing.T) {
	needGo(t)
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	dir := gittest.Repo(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() { a() }\n\nfunc a() {}\n"},
		map[string]string{"main.go": "package main\n\nfunc main() {}\n\nfunc a() {}\n"})
	git := filepath.Join(dir, ".git")
	filepath.Walk(git, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			os.Chmod(p, info.Mode()&^0o222)
		}
		return nil
	})
	t.Cleanup(func() {
		filepath.Walk(git, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				os.Chmod(p, info.Mode()|0o200)
			}
			return nil
		})
	})
	dead, err := New(dir, Langs[0])
	if err != nil || names(dead) != "a" {
		t.Fatalf("dead = %v, %v; want a", dead, err)
	}
}

func needVulture(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("vulture"); err != nil {
		t.Skip("vulture is not installed")
	}
}

// In Python, a function the change stopped calling and an import it left over are new dead code;
// what was dead before, what a test uses and what a decorator registers are not.
func TestPython(t *testing.T) {
	needVulture(t)
	dir := gittest.Repo(t, map[string]string{
		"app/core.py":        "def helper():\n    return 1\n\n\ndef old():\n    return 2\n\n\ndef tested():\n    return 3\n",
		"app/main.py":        "from app.core import helper\n\n\ndef main():\n    return helper()\n\n\nif __name__ == '__main__':\n    main()\n",
		"app/web.py":         "import flask\napp = flask.Flask(__name__)\n\n\n@app.route('/x')\ndef x():\n    return 'x'\n",
		"tests/test_core.py": "from app.core import tested\n\n\ndef test_tested():\n    assert tested() == 3\n",
		".venv/lib/junk.py":  "def nobody(): pass\n",
		".gitignore":         ".venv/\n",
	}, map[string]string{
		"app/main.py": "import os\n\n\ndef main():\n    return 1\n\n\nif __name__ == '__main__':\n    main()\n",
	})
	dead, err := New(dir, langNamed(t, "Python"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range dead {
		got = append(got, f.String())
	}
	want := "app/core.py:1: unused function 'helper'\napp/main.py:1: unused import 'os'"
	if strings.Join(got, "\n") != want {
		t.Fatalf("new dead code:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
	var b strings.Builder
	if code := Main(dir, []string{"app/main.py", "README.md"}, &b); code != ExitFindings || !strings.Contains(b.String(), "How to fix") {
		t.Fatalf("Main: exit %d: %s", code, b.String())
	}
	os.WriteFile(filepath.Join(dir, "app/main.py"), []byte("def main(:\n"), 0o644)
	b.Reset()
	if code := Main(dir, []string{"app/main.py"}, &b); code != ExitFindings || !strings.Contains(b.String(), "does not parse") {
		t.Fatalf("a syntax error is a finding: exit %d: %s", code, b.String())
	}
}

// A missing analyser is unchecked, never passed.
func TestMissingAnalyserIsUnchecked(t *testing.T) {
	dir := gittest.Repo(t, map[string]string{"a.py": "x = 1\n"}, nil)
	t.Setenv("PATH", "")
	var b strings.Builder
	if code := Main(dir, []string{"a.py"}, &b); code != ExitUnavailable || !strings.Contains(b.String(), "vulture is not installed") {
		t.Fatalf("exit %d: %s", code, b.String())
	}
}

func langNamed(t *testing.T, name string) Lang {
	t.Helper()
	for _, l := range Langs {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("no language %s", name)
	return Lang{}
}

// In JS, an export the change stopped importing and a file nothing imports any more are new dead
// code; a file that was unused before is not, and a test is a user.
func TestJavaScript(t *testing.T) {
	if _, err := exec.LookPath("knip"); err != nil {
		t.Skip("knip is not installed")
	}
	dir := gittest.Repo(t, map[string]string{
		"package.json":  `{"name":"t","type":"module","main":"index.js","scripts":{"test":"node --test"}}`,
		"index.js":      "import { add, twice } from './math.js';\nimport { hello } from './greet.js';\nconsole.log(add(1, 2), twice(2), hello());\n",
		"math.js":       "export function add(a, b) { return a + b; }\nexport function twice(a) { return 2 * a; }\nexport function tested(a) { return a; }\n",
		"math.test.js":  "import test from 'node:test';\nimport { tested } from './math.js';\ntest('t', () => tested(1));\n",
		"greet.js":      "export function hello() { return 'hi'; }\n",
		"old-unused.js": "export const x = 1;\n",
	}, map[string]string{
		"index.js": "import { add } from './math.js';\nconsole.log(add(1, 2));\n",
	})
	dead, err := New(dir, langNamed(t, "TypeScript / JavaScript"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range dead {
		got = append(got, f.String())
	}
	want := "greet.js:1: unused file\nmath.js:2: unused export 'twice'"
	if strings.Join(got, "\n") != want {
		t.Fatalf("new dead code:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
}

func TestParseDetekt(t *testing.T) {
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<checkstyle version="4.3">
<file name="/p/app/A.kt">
	<error line="6" column="5" severity="warning" message="Private property ` + "`x`" + ` is unused." source="detekt.UnusedPrivateProperty" />
	<error line="9" column="1" severity="warning" message="The function f is too long." source="detekt.LongMethod" />
</file>
</checkstyle>`
	dead, err := parseDetekt("/p", []byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 1 || dead[0].String() != "app/A.kt:6: Private property `x` is unused" {
		t.Fatalf("got %v; want only the unused property, relative to the project", dead)
	}
}

// In Kotlin, private code and imports the change left unused are new; what was unused before is not.
func TestKotlin(t *testing.T) {
	if detektAvailable() != nil {
		t.Skip("detekt or java is not installed")
	}
	dir := gittest.Repo(t, map[string]string{
		"A.kt": "package a\n\nimport java.io.File\n\nclass A {\n    fun run(): Int = helper()\n\n    private fun helper(): Int = 1\n}\n",
	}, map[string]string{
		"A.kt": "package a\n\nimport java.io.File\nimport java.util.UUID\n\nclass A {\n    fun run(): Int = 2\n\n    private fun helper(): Int = 1\n}\n",
	})
	dead, err := New(dir, langNamed(t, "Kotlin"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range dead {
		got = append(got, f.String())
	}
	want := "A.kt:4: The import 'java.util.UUID' is unused\nA.kt:9: Private function `helper` is unused"
	if strings.Join(got, "\n") != want {
		t.Fatalf("new dead code:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
}
