package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestProjectEnv(t *testing.T) {
	dir := t.TempDir()
	if got := projectEnv(dir); got != nil {
		t.Fatalf("no file: %v", got)
	}
	os.MkdirAll(filepath.Join(dir, ".keel"), 0o755)
	body := "# jest needs ES modules\nNODE_OPTIONS=--experimental-vm-modules --disable-warning=ExperimentalWarning\n\nnot a line\n1BAD=x\nKEEL_ROLE=worker\nEMPTY=\n"
	os.WriteFile(filepath.Join(dir, ".keel", "env"), []byte(body), 0o644)
	want := []string{"NODE_OPTIONS=--experimental-vm-modules --disable-warning=ExperimentalWarning", "EMPTY="}
	if got := projectEnv(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := projectEnv(filepath.Join(dir, "src", "api")); !reflect.DeepEqual(got, want) {
		t.Fatalf("from a subfolder: got %q", got)
	}
	if got := withEnv([]string{"exec"}, want); !reflect.DeepEqual(got, []string{"exec", "--env", want[0], "--env", want[1]}) {
		t.Fatalf("withEnv: %q", got)
	}
}
