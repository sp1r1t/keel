// keel-plan checks an implementation plan inside a sandbox, where the keel program is not. It is
// the same checks as keel plan check, from the same package.
package main

import (
	"fmt"
	"os"
	"strings"

	"keel/plan"
)

const usage = `keel-plan: check an implementation plan

  keel-plan check <plan>     report every structural fault of a plan; exit 1 when there is one
  keel-plan stages <plan>    show the groups and stages a run would execute

<plan> is a path, or a name for plans/<name>.md. The plan needs its sidecar <name>.plan.json.
`

func main() {
	args := os.Args[1:]
	if len(args) != 2 || (args[0] != "check" && args[0] != "stages") {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	path := plan.Resolve(args[1])
	text, sc, err := plan.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "keel-plan:", err)
		os.Exit(1)
	}
	if args[0] == "stages" {
		lines, err := plan.StageLines(text, sc)
		if err != nil {
			fmt.Fprintln(os.Stderr, "keel-plan:", err)
			os.Exit(1)
		}
		fmt.Println(strings.Join(lines, "\n"))
		return
	}
	faults := plan.Validate(text, sc)
	if len(faults) == 0 {
		fmt.Printf("%s: no fault\n", path)
		return
	}
	fmt.Println(strings.Join(plan.FaultLines(path, faults), "\n"))
	os.Exit(1)
}
