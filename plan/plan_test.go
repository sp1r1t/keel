package plan

import (
	"strings"
	"testing"
)

func step(n, title, create, modify, del string, extra string) string {
	return "#### Step " + n + ": " + title + "\n\n**Files to create**: " + create + "\n\n**Files to modify**: " + modify +
		"\n\n**Files to delete**: " + del + "\n\n" + extra + "\n\n---\n\n"
}

const goodSide = `{"groups":[{"name":"A","steps":["1.1","1.2","1.3"]},{"name":"B","steps":["2.1"]}],
"dependencies":{"1.2":["1.1"],"1.3":["1.1"],"2.1":["1.3"]}}`

func goodPlan() string {
	return "# P\n\n## Implementation Plan\n\n### Phase 1: x\n\n" +
		step("1.1", "One", "`a.go`", "`none`", "`none`", "- do it") +
		step("1.2", "Two", "`b.go`", "`none`", "`none`", "- do it") +
		step("1.3", "Three", "`none`", "\n\n1. `c.go`\n2. `d.go`", "`none`", "- do it") +
		step("2.1", "Four", "`e.go`", "`none`", "`none`", "- do it") +
		"**Total**: 1 phase, 4 steps.\n"
}

func side(t *testing.T, s string) *Sidecar {
	t.Helper()
	sc, err := ParseSidecar("p.plan.json", []byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func faults(t *testing.T, text, sc string) string {
	t.Helper()
	var out []string
	for _, f := range Validate(text, side(t, sc)) {
		out = append(out, f.Step+": "+f.Fault)
	}
	return strings.Join(out, "\n")
}

func TestGoodPlanHasNoFault(t *testing.T) {
	if got := faults(t, goodPlan(), goodSide); got != "" {
		t.Fatalf("faults:\n%s", got)
	}
}

func TestReadSteps(t *testing.T) {
	steps := ReadSteps(goodPlan())
	if len(steps) != 4 || steps[2].Number != "1.3" || steps[2].Title != "Three" {
		t.Fatalf("%+v", steps)
	}
	files, absent := StepFiles(steps[2].Body)
	if absent != nil || strings.Join(files, ",") != "c.go,d.go" {
		t.Fatalf("%v %v", files, absent)
	}
}

func TestFencedHeadingStaysInStep(t *testing.T) {
	text := "## Implementation Plan\n\n#### Step 1.1: A\n\n**Files to create**: `a`\n\n```\n#### Step 9.9: Fake\n---\n```\n\nafter\n"
	steps := ReadSteps(text)
	if len(steps) != 1 || !strings.Contains(steps[0].Body, "after") {
		t.Fatalf("%+v", steps)
	}
}

func TestStepsOutsideSectionIgnored(t *testing.T) {
	text := "## Implementation Plan\n\n#### Step 1.1: A\n\nx\n\n## Notes\n\n#### Step 5.5: B\n"
	if n := len(ReadSteps(text)); n != 1 {
		t.Fatal(n)
	}
	if ReadSteps("no section") != nil {
		t.Fatal("expected nil")
	}
}

func TestSidecarRefusals(t *testing.T) {
	for _, bad := range []string{`not json`, `[]`, `{"groups":[],"model":"x"}`, `{"groups":"x"}`, `{} {}`} {
		if _, err := ParseSidecar("p.plan.json", []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := ParseSidecar("p", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
}

func TestStages(t *testing.T) {
	sc := side(t, goodSide)
	st, err := DeriveStages(sc.Groups[0], sc.Dependencies)
	if err != nil || len(st) != 2 || strings.Join(st[1], ",") != "1.2,1.3" {
		t.Fatalf("%v %v", st, err)
	}
	// a dependency on another group waits for nothing here
	st, _ = DeriveStages(sc.Groups[1], sc.Dependencies)
	if len(st) != 1 {
		t.Fatalf("%v", st)
	}
	if _, err := DeriveStages(Group{Name: "G", Steps: []string{"1", "2"}}, map[string][]string{"1": {"2"}, "2": {"1"}}); err == nil {
		t.Fatal("cycle accepted")
	}
}

func TestFaults(t *testing.T) {
	cases := []struct {
		name, text, side, want string
	}{
		{"two groups hold a step", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3"]},{"name":"B","steps":["2.1","1.1"]}]}`, `hold this step`},
		{"dependency on unknown step", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3","2.1"]}],"dependencies":{"1.2":["9.9"]}}`, `no group holds that step`},
		{"dependency on later group", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3"]},{"name":"B","steps":["2.1"]}],"dependencies":{"1.1":["2.1"]}}`, `later group "B"`},
		{"cycle", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3","2.1"]}],"dependencies":{"1.1":["1.2"],"1.2":["1.1"]}}`, `make a cycle`},
		{"prose step in no group", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3"]}]}`, `no group of the sidecar holds it`},
		{"group step without heading", goodPlan(),
			`{"groups":[{"name":"A","steps":["1.1","1.2","1.3","2.1","3.1"]}]}`, `no step heading for it`},
		{"wrong count", strings.Replace(goodPlan(), "4 steps", "5 steps", 1), goodSide, `states 5 steps`},
		{"make command", strings.Replace(goodPlan(), "- do it", "- run `make test`", 1), goodSide, `runs no build tool`},
		{"same file in one stage", strings.Replace(goodPlan(), "`b.go`", "`c.go`", 1), goodSide, `write the file "c.go"`},
		{"no files", strings.Replace(goodPlan(), "`e.go`", "`none`", 1), goodSide, `names no file`},
		{"missing heading", strings.Replace(goodPlan(), "**Files to delete**: `none`\n\n- do it\n\n---\n\n**Total**", "- do it\n\n---\n\n**Total**", 1), goodSide, `Files to delete`},
		{"drifting line", strings.Replace(goodPlan(), "- do it\n\n---\n\n**Total**", "- see a.go:12\n\n---\n\n**Total**", 1), goodSide, `drifts`},
		{"letter in number", strings.Replace(goodPlan(), "Step 1.1:", "Step 1a.1:", 1),
			`{"groups":[{"name":"A","steps":["1a.1","1.2","1.3","2.1"]}]}`, `digits and dots`},
	}
	for _, c := range cases {
		if got := faults(t, c.text, c.side); !strings.Contains(got, c.want) {
			t.Errorf("%s: want %q in:\n%s", c.name, c.want, got)
		}
	}
}

func TestPaths(t *testing.T) {
	if SidecarPath("plans/x.md") != "plans/x.plan.json" || ProgressPath("plans/x.md") != "plans/x.progress.jsonl" {
		t.Fatal("paths")
	}
}
