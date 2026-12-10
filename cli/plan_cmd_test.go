package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanLoadAndPath(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "x.md")
	os.WriteFile(md, []byte("## Implementation Plan\n"), 0o644)
	if _, _, err := loadPlan(md); err == nil || !strings.Contains(err.Error(), "sidecar is missing") {
		t.Fatalf("missing sidecar not reported: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "x.plan.json"), []byte(`{"groups":[]}`), 0o644)
	if _, sc, err := loadPlan(md); err != nil || sc == nil {
		t.Fatalf("%v", err)
	}
	if p, _ := planPathArg([]string{"demo"}); p != filepath.Join("plans", "demo.md") {
		t.Fatal(p)
	}
	if p, _ := planPathArg([]string{"a/b.md"}); p != "a/b.md" {
		t.Fatal(p)
	}
	if _, err := planPathArg(nil); err == nil {
		t.Fatal("no argument accepted")
	}
}
