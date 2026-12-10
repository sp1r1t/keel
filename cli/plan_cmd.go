package main

import (
	"fmt"
	"os"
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
See: keel docs orchestrator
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
	return planpkg.Resolve(args[0]), nil
}

func loadPlan(path string) (string, *planpkg.Sidecar, error) { return planpkg.Load(path) }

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
	fmt.Println(strings.Join(planpkg.FaultLines(path, faults), "\n"))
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
	lines, err := planpkg.StageLines(text, sc)
	if err != nil {
		return err
	}
	fmt.Println(strings.Join(lines, "\n"))
	return nil
}
