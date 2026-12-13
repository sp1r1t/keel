package main

import (
	"fmt"
	"strings"

	planpkg "keel/plan"
)

// Prompts and answer schemas of the orchestrator's agents. The worker's are in worker.go.

const gateAnswerSchema = `{"type":"object","additionalProperties":false,
"required":["green","needsRework","blocked","summary"],
"properties":{
"green":{"type":"boolean","description":"true when the goal is green after your repairs"},
"needsRework":{"type":"array","description":"steps to send back, each with words for that step alone; [] when none",
 "items":{"type":"object","additionalProperties":false,"required":["step","said"],"properties":{"step":{"type":"string"},"said":{"type":"string"}}}},
"blocked":{"type":"string","description":"what stops the run, or none"},
"summary":{"type":"string","description":"what the goal answered and what you repaired"}}}`

const checkAnswerSchema = `{"type":"object","additionalProperties":false,
"required":["claims","planFaults"],
"properties":{
"claims":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["step","claim","answer","evidence"],"properties":{
 "step":{"type":"string"},"claim":{"type":"string","description":"one line"},
 "answer":{"type":"string","enum":["held","notHeld","notProvable"]},
 "evidence":{"type":"string","description":"a file, a line and a name"},
 "repair":{"type":"string","enum":["resendStep","needsAssertion","needsNewStep","planDisagreement"]},
 "inspect":{"type":"string","description":"the shortest path for a person to see the finding"}}}},
"planFaults":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["fault"],"properties":{
 "fault":{"type":"string"},"steps":{"type":"array","items":{"type":"string"}}}}}}}`

const gateSystemPrompt = `You repair a red gate. The merged tree of a run failed the project's gate goal, or the quality checks a program ran again on the group's files; a program ran both and the output is in your prompt. Every worker of the group has finished and none works beside you.

You ask ONE question: do the files this run wrote stay consistent with each other and with the rest of the tree? You do not judge whether the work meets its goal.

- Fix what is small, test first, in at most three attempts. Run only tests and linters of the files you touch; the program runs the goal again after you.
- Where it is not small, send the steps that own the broken files back in needsRework, with words for THAT step alone. Name what you could not fix rather than try without end.
- Never edit beyond the repair of the red you were given. Record nothing with git.
- green is your own claim and the program checks it by running the goal again. blocked is "none" when nothing blocks; a red with no step and no blocker contradicts itself.
- Relay every worker complaint about a constraint, word for word, in summary.`

const checkSystemPrompt = `You run LAST and ALONE. Every group is complete and the gates are green. You write and repair nothing.

You ask ONE question: is each claim of this run true? A gate asked whether the files agree; neither it nor a worker asked whether the work is DONE. That is yours alone. A green run can hide a step nobody ran, a step that reported done and did less, a claim that no test would report as false, and a plan that disagrees with itself.

For each step that was sent, state its claim in one line and TRY TO REFUTE it. Answer held when you found evidence and could not refute it; notHeld when the tree disagrees; notProvable when you found no evidence or the only evidence is the claim. Where you are not sure, answer notProvable: a guessed held is worse than a gap you show.
Evidence is a file, a line and a name, never "the summary says so". Ask what goes red if the claim becomes false; if the answer is nothing, it is notProvable.
Each claim that is not held gets a repair (resendStep: the work is not there; needsAssertion: it is there and nothing reports it false; needsNewStep: the plan covers it nowhere; planDisagreement) and an inspect: the shortest path for a person to see it.

Start with git diff, never a whole-file read. Read-only commands only (git status, git diff, git log, git show, the test of one file). Also check that the step headings and the plan sidecar agree and report each disagreement in planFaults.
planFaults is only for the plan disagreeing with itself in ways a program cannot see, such as two steps that state one contract differently. keel-plan check already proved the structure, so never report it: a group may hold steps that depend on each other, because Keel runs a group in stages ordered by its dependency edges, and steps of different stages may write the same file. Code that differs from the plan is not a plan fault: it is a notHeld claim of the step that wrote it (a field named otherwise than the plan's contract, for example). Order claims: steps that answered nothing first, then notHeld, most serious first.`

func init() {
	// the role prompts are looked up by rolePrompt in worker.go
	extraRolePrompts = map[string]string{roleGate: gateSystemPrompt, roleCheck: checkSystemPrompt}
}

// extraRolePrompts holds the prompts of the roles besides the worker.
var extraRolePrompts map[string]string

// workerPrompt is the whole task of one step: its body, its boundary, what siblings write.
func workerPrompt(planPath string, st planpkg.Step, boundary, siblings []string, decisions []string, rework string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan file: %s\nStep %s: %s\n\n", planPath, st.Number, st.Title)
	fmt.Fprintf(&b, "Files you may write (your boundary): %s\n", strings.Join(boundary, ", "))
	if len(siblings) > 0 {
		fmt.Fprintf(&b, "Files that other steps of your group write (not yours): %s\n", strings.Join(siblings, ", "))
	}
	if len(decisions) > 0 {
		fmt.Fprintf(&b, "\nDecisions of earlier steps that you must respect:\n")
		for _, d := range decisions {
			fmt.Fprintf(&b, "- %s\n", d)
		}
	}
	fmt.Fprintf(&b, "\n--- THE TASK ---\n#### Step %s: %s\n\n%s\n--- END OF THE TASK ---\n", st.Number, st.Title, st.Body)
	if rework != "" {
		fmt.Fprintf(&b, "\nThe gate sent this step back. Its words about your step alone: %s\nRepair what they name, in place.\n", rework)
	}
	return b.String()
}

func repairPrompt(goal, output string, sent []string, files map[string][]string, said string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The goal that ran: %s\nIt is RED. The last lines of its output:\n\n%s\n\nThe steps that were sent in this group, and the files each owns:\n", goal, output)
	for _, s := range sent {
		fmt.Fprintf(&b, "- step %s: %s\n", s, strings.Join(files[s], ", "))
	}
	if said != "" {
		fmt.Fprintf(&b, "\nWorker complaints about a constraint, word for word:\n%s\n", said)
	}
	return b.String()
}

func checkPrompt(planPath, base string, sent []string, files map[string][]string, reports map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan file: %s (its sidecar is beside it, with .plan.json instead of .md)\nThe run started from commit %s: `git diff %s` shows everything it changed.\n\nThe steps that were SENT; answer for each of them:\n", planPath, base, base)
	for _, s := range sent {
		fmt.Fprintf(&b, "- step %s owns: %s\n  its report: %s\n", s, strings.Join(files[s], ", "), reports[s])
	}
	return b.String()
}

// stepsAnswerSchema is the answer of an agent that carries several steps (--mode group or plan):
// one worker answer for each step.
var stepsAnswerSchema = `{"type":"object","additionalProperties":false,"required":["steps"],"properties":{"steps":{"type":"array","description":"one record for each step of your task, in the order you did them","items":` + workerAnswerSchema + `}}}`

const multiStepSystemPrompt = `You carry out SEVERAL steps of a plan, alone, one after another, in the order your task gives. Nobody works beside you.

Your task is in your prompt: the steps, their bodies, and the files you may write. You write those files and no others; Keel refuses an edit outside them. You may read anything.

- Do one step at a time: write the failing test first, then the code that makes it pass, then run the verification the step names, once. Then go on to the next step. Follow the conventions of the code around you.
- Read your files first (git status, git diff): an earlier attempt may have written some. Finish in place; do not start again.
- Run only the verification each step names; not the whole suite, no make goal. After your answer a program runs the gate.
- A refused command comes with advice: follow it and do not try another form of the same command.
- Record nothing with git: no add, commit, stash, checkout. Use git rm or git mv to delete or rename a tracked file.
- At most three attempts at anything. Then stop that step, report what you tried and the exact message, and go on where later steps do not depend on it.
- Quality checks run after every edit and tell you what to fix. One says a function that was already above the code health standard got worse, and your task cannot be done without refactoring beyond it: do not refactor outside your task and do not exempt the function; report it as a blocker, with the function and its score.
- Complain loudly where a constraint stops you, and never work around it: put it in that step's blocker, even when you found another way.

Your answer has one record for each step of your task, and it is the only record of your work.`

// multiStepPrompt is the task of an agent that carries the given steps in order.
func multiStepPrompt(planPath string, steps []planpkg.Step, boundary []string, rework string, continued bool) string {
	var b strings.Builder
	if continued {
		fmt.Fprintf(&b, "The gate after your last steps is green and they are committed. Here are your next steps.\n\n")
	}
	nums := make([]string, len(steps))
	for i, st := range steps {
		nums[i] = st.Number
	}
	fmt.Fprintf(&b, "Plan file: %s\nYour steps, in this order: %s\n\n", planPath, strings.Join(nums, ", "))
	fmt.Fprintf(&b, "Files you may write (your boundary): %s\n", strings.Join(boundary, ", "))
	if rework != "" {
		fmt.Fprintf(&b, "\n%s\n", rework)
	}
	for _, st := range steps {
		fmt.Fprintf(&b, "\n--- STEP %s ---\n#### Step %s: %s\n\n%s\n--- END OF STEP %s ---\n", st.Number, st.Number, st.Title, st.Body, st.Number)
	}
	return b.String()
}

// simplifyAnswer is the simplify agent's answer.
type simplifyAnswer struct {
	Changed []string `json:"changed"`
	Left    []string `json:"left"`
	Checks  string   `json:"checks"`
}

const simplifyAnswerSchema = `{"type":"object","additionalProperties":false,"required":["changed","left","checks"],
"properties":{
"changed":{"type":"array","items":{"type":"string"},"description":"one line each: what you simplified, shared, removed or did properly, with the file; [] when the work is already simple"},
"left":{"type":"array","items":{"type":"string"},"description":"one line each: what you found and did not change, and why"},
"checks":{"type":"string","description":"what you ran and whether it was green"}}}`

const simplifySystemPrompt = `You run after every step of a plan is done, ALONE. You review the run's complete body of work, not one step, and leave it simpler than you found it. What the code does stays exactly the same.

Look for:
1. Missed opportunities for simplicity: code longer, more indirect or more general than its one use needs. Apply them.
2. Code that makes sense to share: two places that do the same thing, or new code that repeats a helper the project already has. Do not invent an abstraction for two lines that only look alike.
3. Code that is now dead: functions, branches, parameters, imports and tests that nothing reaches any more. Remove them.
4. Leftovers from previous attempts: debug output, commented-out code, half-renamed names, unused variables, TODOs this work already resolved.
5. Shortcuts that were taken: a hard-coded value that belongs in existing config, an error swallowed, a test skipped or weakened, a workaround around a constraint. Do them properly.

- You write only the files the run wrote; Keel refuses an edit outside them. You may read anything.
- No new behaviour and no new features. Where doing a shortcut properly would change behaviour, put it in left instead.
- After each change run the tests of the files you touched, once. No make goal: after your answer a program runs the final gate and a check agent.
- Record nothing with git.
- If the work is already simple, change nothing and say so. Never change code to have something to report.`

// simplifyPrompt is the simplify agent's task: the plan, the run's base and the files it wrote.
func simplifyPrompt(planPath, base string, files []string) string {
	return fmt.Sprintf("Plan file: %s\nThe run started from commit %s: `git diff %s` shows its whole body of work.\nFiles the run wrote, which you may change: %s\n", planPath, base, base, strings.Join(files, ", "))
}
