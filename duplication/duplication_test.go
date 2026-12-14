package duplication

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"keel/gittest"
)

func repo(t *testing.T, committed, changed map[string]string) string {
	t.Helper()
	return gittest.Repo(t, committed, changed)
}

const process = `func process(items []string, limit int) map[string]int {
	counts := map[string]int{}
	for i, it := range items {
		if i >= limit {
			break
		}
		key := strings.ToLower(strings.TrimSpace(it))
		if key == "" || strings.HasPrefix(key, "#") {
			continue
		}
		counts[key]++
		if counts[key] > 3 {
			fmt.Println("often:", key, counts[key])
		}
	}
	return counts
}
`

// renamed is process with other names: still a copy.
var renamed = strings.NewReplacer("process", "tallyUp", "items", "entries", "counts", "tally", "key", "k").Replace(process)

func needJscpd(t *testing.T) {
	if Available() != nil {
		t.Skip("jscpd is not installed")
	}
}

func run(t *testing.T, dir string, args ...string) (string, int) {
	var b strings.Builder
	code := Main(dir, args, &b)
	return b.String(), code
}

func TestNewCopyWithRenamedNamesIsFound(t *testing.T) {
	needJscpd(t)
	dir := repo(t, map[string]string{"a.go": "package a\n\n" + process, "b.go": "package a\n\nfunc other() int { return 1 }\n"},
		map[string]string{"b.go": "package a\n\nfunc other() int { return 1 }\n\n" + renamed})
	out, code := run(t, dir, "b.go")
	if code != ExitFindings || !strings.Contains(out, "b.go:5-21 is a copy of a.go:3-19") || !strings.Contains(out, "renamed") || !strings.Contains(out, "How to fix") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	// The other file of the copy is not the one being checked, but the copy involves it too.
	if _, code := run(t, dir, "a.go"); code != ExitFindings {
		t.Fatal("a.go: the new copy involves it")
	}
}

// A copy that was already there is not the agent's, even when it edits that file.
func TestOldCopyIsNotAFinding(t *testing.T) {
	needJscpd(t)
	dir := repo(t, map[string]string{"a.go": "package a\n\n" + process, "b.go": "package a\n\n" + renamed},
		map[string]string{"b.go": "package a\n\n" + renamed + "\nfunc more() int { return 2 }\n"})
	if out, code := run(t, dir, "b.go"); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

// In a sandbox the repository's .git is read-only: comparing with HEAD must only read it.
func TestReadOnlyGitStillComparesWithHead(t *testing.T) {
	needJscpd(t)
	dir := repo(t, map[string]string{"a.go": "package a\n\n" + process, "b.go": "package a\n\n" + renamed},
		map[string]string{"c.go": "package a\n\n" + strings.ReplaceAll(process, "process", "again")})
	gitDir := filepath.Join(dir, ".git")
	if out, err := exec.Command("chmod", "-R", "a-w", gitDir).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	t.Cleanup(func() { exec.Command("chmod", "-R", "u+w", gitDir).Run() })
	out, code := run(t, dir, "b.go")
	if code != 0 {
		t.Fatalf("b.go holds only an old copy; exit %d:\n%s", code, out)
	}
	out, code = run(t, dir, "c.go")
	if code != ExitFindings || !strings.Contains(out, "c.go:1-19 is a copy of a.go") {
		t.Fatalf("c.go is a new copy; exit %d:\n%s", code, out)
	}
}

func TestWithoutCommitsEveryCopyIsNew(t *testing.T) {
	needJscpd(t)
	dir := t.TempDir()
	exec.Command("git", "-C", dir, "init", "-q").Run()
	os.WriteFile(filepath.Join(dir, "a.py"), []byte(strings.Repeat("def f(xs):\n    total = 0\n    for x in xs:\n        if x > 2:\n            total += x * 3 + len(str(x))\n    return total\n\n", 1)), 0o644)
	os.WriteFile(filepath.Join(dir, "b.py"), []byte("def g(ys):\n    acc = 0\n    for y in ys:\n        if y > 2:\n            acc += y * 3 + len(str(y))\n    return acc\n"), 0o644)
	if out, code := run(t, dir, "--min-tokens", "20", "b.py"); code != ExitFindings {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestMissingJscpdIsUnchecked(t *testing.T) {
	dir := repo(t, map[string]string{"a.go": "package a\n"}, nil)
	t.Setenv("PATH", "/usr/bin:/bin")
	if Available() == nil {
		t.Skip("jscpd is installed system-wide")
	}
	if out, code := run(t, dir, "a.go"); code != ExitUnavailable || !strings.Contains(out, "jscpd") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestFindingsPutsTheCheckedSideFirst(t *testing.T) {
	cs := []Clone{
		{A: Side{"x.go", 1, 9}, B: Side{"y.go", 3, 11}, New: true},
		{A: Side{"y.go", 20, 30}, B: Side{"z.go", 1, 11}, New: false},
		{A: Side{"p.go", 1, 9}, B: Side{"q.go", 1, 9}, New: true},
	}
	got := Findings(cs, []string{"./y.go"})
	if len(got) != 1 || got[0].A.Name != "y.go" || got[0].B.Name != "x.go" {
		t.Fatalf("%+v", got)
	}
}

func TestUsage(t *testing.T) {
	if _, code := run(t, t.TempDir()); code != ExitUsage {
		t.Fatal(code)
	}
	if _, code := run(t, t.TempDir(), "--min-tokens", "x", "a.go"); code != ExitUsage {
		t.Fatal(code)
	}
}
