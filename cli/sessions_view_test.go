package main

import (
	"strings"
	"testing"
	"time"
)

func TestGroupedTableFitsAPhone(t *testing.T) {
	rows := []groupedRow{
		{Folder: "~/projects/keel", Cells: []string{"aab34525", "control", "7bit", "running", "36%", "none", "now"}},
		{Folder: "~/projects/keel-tutorial-v2-keel-runs/keel-tutorial-v2-and-a-long-tail",
			Cells: []string{"1fc17dd2", "worker", "7bit", "waiting", "0.7%", "6.2%", "21h"},
			Note:  "will wake: the account's 5-hour window is at its reserve until it resets"},
		{Folder: "~/projects/keel", Cells: []string{"9639cf3b", "control", "7bit", "idle", "23%", "none", "21h"}},
		{Folder: "~/StudioProjects/suave-gboard-layouts", Cells: []string{"f89fc1b6", "main", "julian", "idle", "102%", "125% +4", "8h"}},
	}
	head := []string{"ID", "KIND", "ACCT", "STATE", "USED", "LIMIT", "LAST"}
	right := []bool{false, false, false, false, true, true, true}
	out := groupedTable(head, right, rows, 54)
	for _, l := range out {
		if n := len([]rune(l)); n > 54 {
			t.Errorf("%d columns: %q", n, l)
		}
		if l != strings.TrimRight(l, " ") {
			t.Errorf("trailing space: %q", l)
		}
	}
	text := strings.Join(out, "\n")
	// Rows of a folder stay together under one heading, in the order folders first appear.
	if strings.Count(text, "~/projects/keel\n") != 1 || strings.Index(text, "9639cf3b") > strings.Index(text, "…") {
		t.Errorf("grouping:\n%s", text)
	}
	if !strings.Contains(text, "…utorial-v2-keel-runs/keel-tutorial-v2-and-a-long-tail\n") || !strings.Contains(text, "    will wake:") {
		t.Errorf("long folder or note:\n%s", text)
	}
	// Numbers are aligned on the right.
	if !strings.Contains(text, "  36%") || !strings.Contains(text, " 102% 125% +4   8h") {
		t.Errorf("alignment:\n%s", text)
	}
}

func TestTableHelpers(t *testing.T) {
	if pct(0.74) != "0.7%" || pct(9.96) != "10%" || pct(125) != "125%" {
		t.Error("pct", pct(0.74), pct(9.96), pct(125))
	}
	if shortAge(30*time.Second) != "now" || shortAge(90*time.Minute) != "1h" || shortAge(72*time.Hour) != "3d" {
		t.Error("shortAge")
	}
	if got := wrapIndented("one two three four", "  ", 11); strings.Join(got, "|") != "  one two|  three|  four" {
		t.Errorf("wrap %q", got)
	}
	if fitLeft("abcdef", 4) != "…def" || fitLeft("abc", 4) != "abc" {
		t.Error("fitLeft")
	}
}

func TestWrapHanging(t *testing.T) {
	got := wrapHanging("gates: none written, since Keel knows no toolchain here", "  ", 24)
	want := []string{"gates: none written,", "  since Keel knows no", "  toolchain here"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	for _, l := range got {
		if len(l) > 24 {
			t.Errorf("too long: %q", l)
		}
	}
}
