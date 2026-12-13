package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReportFromProgress(t *testing.T) {
	green := true
	answer, _ := json.Marshal(WorkerAnswer{Step: "1.2", Status: "done", Summary: "Added the spawner.", CarryForwardDefect: "game-core.js ends wrong."})
	lines := []ProgressLine{
		{Run: "r1", Kind: "runStarted", Branch: "keel/p", Base: "0123456789", Groups: nil},
		{Run: "r0", Kind: "step", Group: "A", Step: "9.9", Status: "done"}, // another run
		{Run: "r1", Kind: "step", Group: "A", Step: "1.10", Status: "done", Usage: &Usage{Input: 1, CacheWrite: 1000, CacheRead: 12345, Output: 10}, CostUSD: 0.4},
		{Run: "r1", Kind: "step", Group: "A", Step: "1.2", Status: "done", Answer: answer},
		{Run: "r1", Kind: "gate", Group: "A", Green: &green},
		{Run: "r1", Kind: "check", Claims: []Claim{{Step: "1.2", Claim: "c", Answer: "held"}, {Step: "1.10", Claim: "d", Answer: "notHeld", Evidence: "e"}},
			Usage: &Usage{Input: 2, Output: 5}, CostUSD: 0.12},
		{Run: "r1", Kind: "runEnded", Ended: "completed"},
	}
	rep := buildReport(lines, "r1", "p", map[string]string{"1.2": "Spawner", "1.10": "Tenth"})
	if len(rep.Groups) != 1 || len(rep.Groups[0].Steps) != 2 || rep.Groups[0].Steps[0].Num != "1.2" || rep.Groups[0].Gate != "green" {
		t.Fatalf("steps in number order, other runs left out: %+v", rep.Groups)
	}
	if stepMark(rep.Groups[0].Steps[0]) != "warn" || rep.Total.USD < 0.519 || rep.Total.CacheRead != 12345 {
		t.Fatalf("a defect is a warning; costs add up: %+v", rep.Total)
	}
	out := rep.terminal(100, style{})
	for _, want := range []string{"✓ completed", "! 1.2   Spawner", "defect     game-core.js ends wrong.", "1 not held · 1 held", "12,345", "$0.52"} {
		if !strings.Contains(out, want) {
			t.Errorf("terminal report lacks %q:\n%s", want, out)
		}
	}
	// The cost column lines up: every cost row ends at the same column.
	var ends []int
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "$0.") {
			ends = append(ends, len([]rune(l)))
		}
	}
	if len(ends) != 3 || ends[0] != ends[1] || ends[1] != ends[2] {
		t.Errorf("cost rows end at %v", ends)
	}
	if md := rep.markdown(); !strings.Contains(md, "| total | 3 | 1,000 | 12,345 | 15 | $0.52 |") || !strings.Contains(md, "- **defect:** game-core.js ends wrong.") {
		t.Errorf("markdown:\n%s", md)
	}
}

func TestReportShowsHooks(t *testing.T) {
	ans, _ := json.Marshal(hookAnswer{Changed: []string{"scene.js: one obstacle field name instead of two"}, Left: []string{"game.js: the restart delay is a shortcut but changes the feel"}, Checks: "node --test green"})
	lines := []ProgressLine{
		{Run: "r1", Kind: "runStarted", Branch: "keel/p", Base: "0123456789"},
		{Run: "r1", Kind: "hook", Hook: "simplify", Answer: ans, Usage: &Usage{Input: 1, Output: 2}, CostUSD: 0.07},
		{Run: "r1", Kind: "runEnded", Ended: "completed"},
	}
	rep := buildReport(lines, "r1", "p", nil)
	out := rep.terminal(100, style{})
	for _, want := range []string{"Hook /simplify", "1 changed · 1 left", "changed scene.js: one obstacle field", "left    game.js: the restart", "checks  node --test green", "hooks"} {
		if !strings.Contains(out, want) {
			t.Errorf("terminal report lacks %q:\n%s", want, out)
		}
	}
	if md := rep.markdown(); !strings.Contains(md, "- **changed:** scene.js") || !strings.Contains(md, "## Hook /simplify") || !strings.Contains(md, "| hooks |") {
		t.Errorf("markdown:\n%s", md)
	}
}
