package main

import (
	"path/filepath"
	"testing"

	planpkg "keel/plan"
)

func tr(b bool) *bool { return &b }

func started(run string, groups ...planpkg.Group) ProgressLine {
	return ProgressLine{Run: run, Kind: "runStarted", Groups: groups}
}

func TestCompletedSteps(t *testing.T) {
	g := planpkg.Group{Name: "A", Steps: []string{"1.1", "1.2"}}
	lines := []ProgressLine{
		started("r1", g),
		{Run: "r1", Kind: "step", Step: "1.1", Status: "done"},
		{Run: "r1", Kind: "step", Step: "1.2", Status: "notDone"},
		{Run: "r1", Kind: "gate", Group: "A", Green: tr(true)},
	}
	done := completedSteps(lines)
	if !done["1.1"] || done["1.2"] {
		t.Fatalf("%v", done)
	}
	// a red gate keeps a done step incomplete
	red := append(append([]ProgressLine{}, lines[:3]...), ProgressLine{Run: "r1", Kind: "gate", Group: "A", Green: tr(false)})
	if len(completedSteps(red)) != 0 {
		t.Fatal("red gate")
	}
	// a later green gate after rework completes it (last wins)
	redThenGreen := append(append([]ProgressLine{}, red...), ProgressLine{Run: "r1", Kind: "gate", Group: "A", Green: tr(true)})
	if !completedSteps(redThenGreen)["1.1"] {
		t.Fatal("last gate wins")
	}
	// the barrier does not count as a group gate
	barrier := []ProgressLine{started("r1", g), {Run: "r1", Kind: "step", Step: "1.1", Status: "done"}, {Run: "r1", Kind: "gate", Barrier: true, Group: "A", Green: tr(true)}}
	if len(completedSteps(barrier)) != 0 {
		t.Fatal("barrier counted as a group gate")
	}
	// a notHeld claim after the worker un-marks the step; a new worker line completes it again
	held := append(append([]ProgressLine{}, lines...), ProgressLine{Run: "r1", Kind: "check", Claims: []Claim{{Step: "1.1", Answer: "notHeld"}}})
	if completedSteps(held)["1.1"] {
		t.Fatal("notHeld ignored")
	}
	again := append(append([]ProgressLine{}, held...),
		started("r2", g),
		ProgressLine{Run: "r2", Kind: "step", Step: "1.1", Status: "doneWithDeviation"},
		ProgressLine{Run: "r2", Kind: "gate", Group: "A", Green: tr(true)})
	if !completedSteps(again)["1.1"] {
		t.Fatal("a later run must complete it again")
	}
	// the step moved to another group in a later plan: the run that did the work decides
	moved := append(append([]ProgressLine{}, lines...), started("r2", planpkg.Group{Name: "B", Steps: []string{"1.1"}}))
	if !completedSteps(moved)["1.1"] {
		t.Fatal("moved step lost")
	}
}

func TestProgressFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.progress.jsonl")
	if len(readProgress(p)) != 0 {
		t.Fatal("missing file")
	}
	appendProgress(p, ProgressLine{Run: "r", Kind: "step", Step: "1", Status: "done", Usage: &Usage{Output: 5}})
	appendProgress(p, ProgressLine{Run: "r", Kind: "gate", Group: "A", Green: tr(true)})
	// a torn line is skipped
	f, _ := openAppend(p)
	f.WriteString(`{"run":"r","kind":"ste`)
	f.Close()
	got := readProgress(p)
	if len(got) != 2 || got[0].Usage.Output != 5 || got[0].TS == "" || !*got[1].Green {
		t.Fatalf("%+v", got)
	}
}
