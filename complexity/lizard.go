package complexity

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// lizard measures about twenty languages with the lizard tool (Python, MIT, 12 MB with pygments,
// which it imports at start): cognitive complexity (-Ecognitive, Sonar's measure), lines, parameters,
// nesting, and cyclomatic complexity with a switch counted once (-Emodified). Go comes first from
// goAdapter, which measures cognitive complexity of a function with its closures; lizard measures a
// closure as a function of its own.
type lizard struct{}

var lizardExts = map[string]bool{
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".hh": true,
	".java": true, ".cs": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true, ".ts": true, ".tsx": true,
	".py": true, ".rb": true, ".php": true, ".swift": true, ".scala": true, ".kt": true, ".kts": true,
	".rs": true, ".lua": true, ".m": true, ".erl": true, ".go": true,
}

func (lizard) Name() string            { return "lizard" }
func (lizard) Handles(ext string) bool { return lizardExts[ext] }
func (lizard) Provides() []Metric      { return []Metric{Cognitive, Cyclomatic, Lines, Params, Nesting} }

// Available runs lizard once, so a command that is installed but cannot start here (a sandbox
// that may not read its files, a broken interpreter) counts as missing, not as a file that does not
// parse.
func (lizard) Available() error {
	if _, err := exec.LookPath("lizard"); err != nil {
		return errors.New("the lizard command is not installed")
	}
	var errb bytes.Buffer
	cmd := exec.Command("lizard", "--version")
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the lizard command does not run: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}

func (lizard) Measure(path, _ string) ([]Function, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("lizard", "-Emodified", "-Ens", "-Ecognitive", "--csv", path)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		// lizard exits 1 when it warns; only a missing result is a failure. lizard reads every
		// file it is given, valid or not, so no result means lizard itself did not run.
		if out.Len() == 0 {
			return nil, fmt.Errorf("%w: lizard does not run: %v: %s", ErrUnavailable, err, strings.TrimSpace(errb.String()))
		}
	}
	return parseLizard(out.Bytes())
}

// parseLizard reads lizard's CSV: nloc, ccn, tokens, params, length, location, file, function,
// long name, start, end, and then one column per extension in the order given: nesting depth (-Ens)
// and cognitive complexity (-Ecognitive).
func parseLizard(b []byte) ([]Function, error) {
	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("lizard output: %v", err)
	}
	var fns []Function
	for _, row := range rows {
		if len(row) < 13 {
			continue
		}
		n := make([]int, 0, 7)
		for _, i := range []int{0, 1, 3, 9, 10, 11, 12} {
			v, err := strconv.Atoi(strings.TrimSpace(row[i]))
			if err != nil {
				return nil, fmt.Errorf("lizard output: %q is not a number", row[i])
			}
			n = append(n, v)
		}
		fns = append(fns, Function{Name: row[7], Start: n[3], End: n[4], Metrics: map[Metric]int{
			Lines: n[0], Cyclomatic: n[1], Params: n[2], Nesting: n[5], Cognitive: n[6],
		}})
	}
	return fns, nil
}
