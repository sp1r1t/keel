package main

import (
	"bufio"
	"encoding/json"
	"os"
	"sync"
	"time"

	planpkg "keel/plan"
)

// The progress file (<plan>.progress.jsonl) is the audit trail of a plan: one JSON line for each
// event of each run, appended by the orchestrator and by nobody else, never edited. A step counts as
// complete by the rules in completedSteps, which read this file alone, so a plan resumes exactly.

// Claim is one claim of the check agent about a step.
type Claim struct {
	Step     string `json:"step"`
	Claim    string `json:"claim"`
	Answer   string `json:"answer"` // held, notHeld, notProvable
	Evidence string `json:"evidence"`
	Repair   string `json:"repair,omitempty"`
	Inspect  string `json:"inspect,omitempty"`
}

// PlanFault is a disagreement of the plan with itself, found by the check agent.
type PlanFault struct {
	Fault string   `json:"fault"`
	Steps []string `json:"steps,omitempty"`
}

// ProgressLine is one line of the progress file. Kind says which fields are set.
type ProgressLine struct {
	Run  string `json:"run"`
	TS   string `json:"ts"`
	Kind string `json:"kind"` // runStarted, step, gate, check, runEnded

	// runStarted
	Branch string          `json:"branch,omitempty"`
	Base   string          `json:"base,omitempty"` // commit the run started from
	Groups []planpkg.Group `json:"groups,omitempty"`

	// step, gate
	Group   string          `json:"group,omitempty"`
	Step    string          `json:"step,omitempty"`
	Status  string          `json:"status,omitempty"` // step: the worker's status
	Answer  json.RawMessage `json:"answer,omitempty"` // the agent's structured answer
	Green   *bool           `json:"green,omitempty"`  // gate
	Barrier bool            `json:"barrier,omitempty"`
	Blocked string          `json:"blocked,omitempty"`
	Tail    string          `json:"tail,omitempty"` // gate: last lines of the goal's output

	Hook string `json:"hook,omitempty"` // hook: the post-plan hook

	// check
	Claims     []Claim     `json:"claims,omitempty"`
	PlanFaults []PlanFault `json:"planFaults,omitempty"`

	// every agent line
	Session string   `json:"session,omitempty"`
	Usage   *Usage   `json:"usage,omitempty"`
	CostUSD float64  `json:"costUsd,omitempty"`
	Turns   int      `json:"turns,omitempty"`
	Denials int      `json:"denials,omitempty"`
	Refused []string `json:"refused,omitempty"` // each refused tool call: tool and command or file
	Unruled []string `json:"unruled,omitempty"` // patterns of refused commands that no rule allowed
	Error   string   `json:"error,omitempty"`

	// runEnded
	Ended string `json:"ended,omitempty"` // completed, halted, stopped
	Said  string `json:"said,omitempty"`
}

var progressMu sync.Mutex

// appendProgress writes one line, with one write of one buffer so a crash tears at most the last line.
func appendProgress(path string, l ProgressLine) error {
	if l.TS == "" {
		l.TS = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	progressMu.Lock()
	defer progressMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// readProgress returns the lines of the file, skipping a line it cannot parse. A missing file is empty.
func readProgress(path string) []ProgressLine {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []ProgressLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var l ProgressLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Kind != "" {
			out = append(out, l)
		}
	}
	return out
}

// completedSteps applies the completeness rule. For a step, take its last worker line and read the
// run from it. In that run's runStarted line, find the group that holds the step. The step is
// complete when the worker said done or doneWithDeviation, the last gate line of that run and group
// is green, and no later check claim about the step says notHeld. Last line wins everywhere, so a
// notHeld claim un-marks a step and the next run sends it again.
func completedSteps(lines []ProgressLine) map[string]bool {
	lastWorker := map[string]ProgressLine{}
	groupOf := map[string]map[string]string{} // run -> step -> group
	lastGate := map[string]bool{}             // run+"\x00"+group -> green
	notHeldAfter := map[string]int{}          // step -> index of the last notHeld claim
	workerIdx := map[string]int{}
	for i, l := range lines {
		switch l.Kind {
		case "runStarted":
			m := map[string]string{}
			for _, g := range l.Groups {
				for _, s := range g.Steps {
					m[s] = g.Name
				}
			}
			groupOf[l.Run] = m
		case "step":
			lastWorker[l.Step], workerIdx[l.Step] = l, i
		case "gate":
			if !l.Barrier && l.Green != nil {
				lastGate[l.Run+"\x00"+l.Group] = *l.Green
			}
		case "check":
			for _, c := range l.Claims {
				if c.Answer == "notHeld" {
					notHeldAfter[c.Step] = i
				}
			}
		}
	}
	done := map[string]bool{}
	for step, w := range lastWorker {
		if w.Status != "done" && w.Status != "doneWithDeviation" {
			continue
		}
		group, ok := groupOf[w.Run][step]
		if !ok || !lastGate[w.Run+"\x00"+group] {
			continue
		}
		if at, bad := notHeldAfter[step]; bad && at > workerIdx[step] {
			continue
		}
		done[step] = true
	}
	return done
}

func openAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}
