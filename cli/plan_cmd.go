package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	planpkg "keel/plan"
)

const planHelpText = `keel plan: check and inspect an implementation plan

  keel plan check <plan>     report every structural fault of a plan
  keel plan stages <plan>    show the groups and stages a run would execute

<plan> is a path, or a bare name meaning plans/<name>.md. A plan is three files with one name: the
prose (<name>.md, with an "## Implementation Plan" section of steps), the sidecar
(<name>.plan.json: groups and dependencies) and the progress file (<name>.progress.jsonl).

check exits 0 when the plan has no fault and 1 when it has, one line per fault. Run it before a
plan is executed: a fault found here costs nothing, the same fault found by a worker costs tokens.
`

func planCmd(args []string) error {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		fmt.Print(planHelpText)
		return nil
	}
	switch args[0] {
	case "check":
		return planCheck(args[1:])
	case "stages":
		return planStages(args[1:])
	}
	return fmt.Errorf("unknown plan command %q (see keel plan --help)", args[0])
}

func planPathArg(args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("give one plan: a path, or a name for plans/<name>.md")
	}
	p := args[0]
	if !strings.ContainsAny(p, "/.") {
		p = filepath.Join("plans", p+".md")
	}
	return p, nil
}

func loadPlan(path string) (string, *planpkg.Sidecar, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	sp := planpkg.SidecarPath(path)
	data, err := os.ReadFile(sp)
	if err != nil {
		return "", nil, fmt.Errorf("%s: the sidecar is missing; the plan needs %s (groups and dependencies)", path, sp)
	}
	sc, err := planpkg.ParseSidecar(sp, data)
	if err != nil {
		return "", nil, err
	}
	return string(text), sc, nil
}

func planCheck(args []string) error {
	path, err := planPathArg(args)
	if err != nil {
		return err
	}
	text, sc, err := loadPlan(path)
	if err != nil {
		return err
	}
	faults := planpkg.Validate(text, sc)
	if len(faults) == 0 {
		fmt.Printf("%s: no fault\n", path)
		return nil
	}
	for _, f := range faults {
		if f.Step == "" {
			fmt.Printf("%s: %s\n", path, f.Fault)
		} else {
			fmt.Printf("%s: step %s: %s\n", path, f.Step, f.Fault)
		}
	}
	os.Exit(1)
	return nil
}

func planStages(args []string) error {
	path, err := planPathArg(args)
	if err != nil {
		return err
	}
	text, sc, err := loadPlan(path)
	if err != nil {
		return err
	}
	titles := map[string]string{}
	for _, s := range planpkg.ReadSteps(text) {
		titles[s.Number] = s.Title
	}
	for _, g := range sc.Groups {
		fmt.Printf("group %s\n", g.Name)
		stages, err := planpkg.DeriveStages(g, sc.Dependencies)
		if err != nil {
			return err
		}
		for i, st := range stages {
			var parts []string
			for _, s := range st {
				parts = append(parts, s+" "+titles[s])
			}
			fmt.Printf("  stage %d (parallel): %s\n", i+1, strings.Join(parts, "; "))
		}
		fmt.Println("  gate")
	}
	fmt.Println("final gate, then check")
	return nil
}
