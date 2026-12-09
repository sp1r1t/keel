package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutocomplete(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	target := filepath.Join(h, ".zsh", "completions", "_keel")

	if err := autocomplete([]string{"zsh"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != zshCompletion {
		t.Fatal("zsh script not installed")
	}
	// Up to date: the file is not rewritten.
	before, _ := os.Stat(target)
	if err := autocomplete([]string{"zsh"}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(target); !after.ModTime().Equal(before.ModTime()) {
		t.Error("an up-to-date script must not be rewritten")
	}
	// A stale script is replaced.
	os.WriteFile(target, []byte("old"), 0o644)
	if err := autocomplete([]string{"zsh"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != zshCompletion {
		t.Error("stale script not replaced")
	}
	// An existing _keel elsewhere in a usual place is kept as the place.
	os.Remove(target)
	other := filepath.Join(h, ".zfunc", "_keel")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("old"), 0o644)
	if err := autocomplete([]string{"zsh"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); string(b) != zshCompletion {
		t.Error("the existing _keel was not updated")
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("a second copy was installed")
	}
	// bash, a chosen path, and an unknown shell.
	if err := autocomplete([]string{"bash"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(h, ".local", "share", "bash-completion", "completions", "keel")); string(b) != bashCompletion {
		t.Error("bash script not installed")
	}
	p := filepath.Join(t.TempDir(), "x", "keel.bash")
	if err := autocomplete([]string{"bash", "--path", p}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != bashCompletion {
		t.Error("--path ignored")
	}
	if autocomplete([]string{"fish"}) == nil {
		t.Error("fish must be refused")
	}
}

func TestRegulateListEntries(t *testing.T) {
	project := isolate(t)
	regulateAdd([]string{"allow", "npm run *", "--project", project})
	regulateAdd([]string{"deny", "npx", "--reason", "Run the tool directly.", "--project", project})
	regulateAdd([]string{"allow", "gh pr view", "--global"})
	read := func(args ...string) string {
		r, w, _ := os.Pipe()
		stdout := os.Stdout
		os.Stdout = w
		err := regulateList(args)
		w.Close()
		os.Stdout = stdout
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 4096)
		n, _ := r.Read(b)
		return string(b[:n])
	}
	if got := read("--entries", "--project", project); got != "npm run *\tallow\nnpx\tdeny\n" {
		t.Errorf("project entries: %q", got)
	}
	if got := read("--entries", "--global"); got != "gh pr view\tallow\n" {
		t.Errorf("global entries: %q", got)
	}
}
