---
description: Write the implementation plan of a change and its .plan.json sidecar, so that keel run can execute it
argument-hint: <plan path or name>
---

# Plan Execution — Write a Plan That Keel Can Run

This command writes the **Implementation Plan** of a change and its sidecar `.plan.json`: the steps,
their file boundaries, the groups and the dependencies. The user then runs `keel run` on the host:
it validates the plan again, starts worker agents in worker sandboxes, runs the gates and a final check,
and leaves a git branch to review. **You do not run the plan and you do not start workers.** Your job
ends when the validator is clean and the user has the `keel run` command.

Every step you write travels whole into the prompt of a worker agent that has never seen this
conversation. A step that is vague gets a guess; a step that names no file cannot be given to anyone.

## Arguments

`$ARGUMENTS` — the plan. A path is used as given; a bare name means `plans/<name>.md`.

- **If the file exists** (for example written by `/impact-analysis`), append the
  `## Implementation Plan` section to it, after the existing content. Never create a second file for
  the same change.
- **If it does not exist**, create it with a short problem statement above the plan.
- The sidecar is the plan path with `.md` replaced by `.plan.json`, for example
  `plans/add-login.plan.json` beside `plans/add-login.md`.

## Inputs

- **If the plan holds an impact analysis**, read its Clarified Requirements, Functional Gaps with their
  verification criteria and examples, Affected Files, How the project is verified, Anti-goals
  Evaluation and Risks. Each phase covers named gaps; each phase outcome refers to their criteria. An
  anti-goal is a hard constraint: where a phase cannot respect it, ask the user before you go on.
- Read the code the plan changes. Cite the files that hold a pattern to follow.

## The three passes

### Pass 1: Phase outline

Before any detail, write a **phase outline only**: a numbered list of phases, each with a name, a
one-line goal ("the user can do X"), and the gaps it covers. No steps, no file lists, no commands.
Present it with AskUserQuestion and wait for approval. The user may reorder, merge, split, add or
remove phases.

### Pass 2: The steps

Write the plan under one heading, exactly `## Implementation Plan`. Nothing else reads a step outside
that section.

Start with a reference table of the patterns to follow:

```markdown
### Reference Files

| Pattern               | Reference file    |
| :-------------------- | :---------------- |
| A module and its test | `src/greeting.go` |
```

Then one block per phase, with its steps:

```markdown
### Phase N: [What the user can do]

**Goal**: [what the user can do after this phase]

#### Step N.1: [Title]

**Goal**: [one sentence]

**Files to create**: `none`, or a numbered list

1. `src/area/new_module.go`
2. `src/area/new_module_test.go`

**Files to modify**: `none`, or a numbered list

1. `src/area/existing.go`

**Files to delete**: `none`, or a numbered list

**Written also by**: `none`

- [What the step does, and the decisions it must respect.]

**Verification**: `go test ./src/area -run NewModule`

---

#### Phase N Outcome

**What changed for the user**: [the capability that is new or different]

**How to evaluate**: [the gap criteria and examples this phase delivers, or manual steps]
```

End the plan with a summary table and one **Total** line that states the count of steps. The validator
compares that count with the step headings:

```markdown
| Phase | Goal              | Steps | Evaluation reference |
| ----: | :---------------- | ----: | :------------------- |
|     1 | User can create X |     3 | Gap 1, Gap 2         |

**Total**: 2 phases, 5 steps.
```

#### Code health before the steps

A worker may not make a function that is already above the project's code health standard worse,
and may not refactor beyond its step. So the plan does that refactoring, before the step that needs it:

1. Run `host complexity --all <file>...` on every existing file the plan changes. It lists the
   functions above the standard (no output: none).
2. For each listed function that a step will change, add a step before it, in the same or an earlier
   group, that refactors the function within the standard without changing what it does, with its
   tests ("split `sessions` into argument parsing and output"). Leave the functions no step touches.
3. A function whose high score is right (a table of cases, read top to bottom) gets no refactoring
   step; say so in the step that changes it, and that step adds a `keel:allow-complexity <reason>`
   comment above it. Every such comment is listed in the run's report.

### Pass 3: Dependencies and groups

Derive the execution structure over all phases and steps, write the sidecar, and end with the
validator. See the sections below.

## Step rules

- **A step heading is exactly `Step <number>: <title>`**, at any heading level, and a step number holds
  digits and dots only (`2.1`, never `2a.1`).
- **Three or four files at most per step**; one or two is better. One topic per step. Each step can be
  verified on its own.
- **The test file goes in the same step as the source file.** The step writes the failing test first. A
  step that changes behaviour updates its tests in the same step.
- **Every step states all three file lists**, and an empty list says `none`. The union of the three IS
  the file boundary of the step: Keel refuses a worker's edit of any other file. Never restate it in
  prose. A step that names no file cannot be given to an agent.
- **`Written also by`** names the other steps that write a file of this step. Pass 2 writes `none`;
  Pass 3 fills it in.
- **A step body travels whole into the worker's prompt**, so it must read on its own: its goal, its three
  lists, its exact verification commands, and the exact heading of anything it expects the worker to look
  up (a `Gap 3`, a `Phase 2`, the `Reference Files` table). A decision the step leaves open is a decision
  the worker takes for you.
- **A step names a test by its name, never by a line number** of a file another step writes. The line
  moves before the step reads it.
- **A step states no claim about itself that nothing checks** ("this step stays in its lane"). State
  what it does; the file lists and the gates state the rest.
- No timelines and no release sequence. Code only as short pseudo-code where the complexity needs it.

## Step verification

Every step has a verification command, run from the project root, over its OWN files: the project's
test command narrowed to the step's test files or test names, and its linter or formatter over the
step's files. Use the project's real commands, as the impact analysis recorded them, called directly
(no wrapper scripts, no `npx`).

**No step names a make command, not even to say that it does not run one.** A step body goes whole into
the worker's prompt, Keel's regulator refuses every make goal to a worker, and the validator reports a
step body that names one. The gates run the project's makefile goals, and the gates are not steps.
Write "the whole suite answers at the gate", never the command.

**A run of a whole test project is not a step verification.** It reads the half-written files of the
siblings and reports their failures as the step's own. Name the test files or tests the step lists.

**A worker has nobody to ask.** A shell command that no regulator rule allows is refused and the worker
cannot verify its step. Keel's standard rules already allow the everyday commands in every project:
reading tools, `sed`, `perl`, `cp`, `mv`, `mkdir`, `rm` without `-r`, formatters (`prettier`, `gofmt`,
`black`, `rustfmt`), `node`, `jest`, `vitest`, `tsc`, `eslint`, `pytest`, `ruff`, `cargo`, `python` on a
file, `node_modules/.bin/*`, `npm|pnpm|yarn test|run|exec`, `go build|test|vet|run`. After the validator
is clean, list every command the steps run that is not one of these, check it against
`.keel/regulator.json` (`keel regulate` is a host command: read the file), and for each one that is not
allowed end your reply with the command that would allow it, alone in a fenced code block:

    keel regulate add allow "go test *" --project <the project folder>

## Dependency analysis (Pass 3)

1. **Per-step dependencies.** For each step, list the steps whose output it uses: a file another step
   creates, a function or class another step adds. **An import is a dependency**: a step whose new file
   imports a module waits for the step that creates it, even inside one group. The stages of a group come
   from the declared dependencies alone, so an undeclared import starts the importer before its module
   exists. Write the edge.
2. **Cross-phase dependencies**: which phases need an earlier one, and why.
3. **Shared files**: two steps that write one file never run at one time. Put them in one group with a
   dependency between them, or in two groups, and fill in `Written also by` for both.
4. **Shared logic**: steps that run at one time cannot see each other's code, so each writes its own
   copy of what they both need: a parser, a format, a validation. Where two or more steps need the same
   logic, give it a step of its own before them, in its own file (`expense.go` with `parseExpense`), and
   make them depend on it. That step names the shared function and its error texts, and the later steps
   say to call it. The post-plan `/simplify` does not repair this afterwards: two copies whose error
   texts differ cannot be merged without changing behaviour, so it leaves them.
5. **The groups.** **A group exists so that the tree is green at its end.** It is the smallest set of
   steps after which the gate can answer green. One gate runs after each group, so the groups ARE the
   gate placement.
   - A group is not "the steps that can run at one time". A step that renames a function leaves the
     callers broken; the step that moves the callers is in the same group, because no gate can answer
     green between them.
   - A step number does not give a group. A group can draw steps from several phases.
   - Resolve every cycle before you finish. A cycle is a planning fault.

## The sidecar

Write `plans/<plan>.plan.json` beside the plan. It holds ONE JSON object and nothing else:

```json
{
  "groups": [
    { "name": "A", "steps": ["1.1", "1.2"] },
    { "name": "B", "steps": ["2.1", "2.2", "3.1"] }
  ],
  "dependencies": {
    "1.2": ["1.1"],
    "2.2": ["2.1"],
    "3.1": ["1.2"]
  }
}
```

`groups` is the run order; every step of the Implementation Plan is in exactly one group. `dependencies`
is keyed by the step that WAITS, and its value lists every step it waits for. A step that waits for
nothing has no key. Steps of one group that wait for nothing inside the group run at the same time, one
worker agent each.

Five rules bind the sidecar:

- **A dependency never points at a step of a later group.**
- **A dependency inside a group orders two steps and places no gate.** A gate sits only between two groups.
- **The sidecar states no file list.** The three lists of the step body are the file boundary.
- **The gates and the final gate are not in the sidecar.** A run puts one gate between every two groups
  and one final gate after the last group.
- **The sidecar holds no other key** but the optional `branch` (below): no model, no effort, no per-gate
  command. Where a plan needs something these fields cannot say, say so in the plan and stop.

### The branch

A plan runs on a git branch under `keel/`, in a worktree of its own. Without `branch` it gets
`keel/<plan>`. Several plans can share one branch and run on it one after another; the branch is
merged into the branch it started from when the user runs `keel branch merge`. List the existing ones
with `git branch --list 'keel/*'`. If there are any, or the user spoke of a branch, ask with
AskUserQuestion whether this plan starts its own branch or continues one, and name it in the sidecar
without the `keel/` prefix:

```json
{ "groups": [...], "dependencies": {...}, "branch": "login" }
```

A plan that continues a branch builds on that branch's code, not on the project folder's: read the
branch with `git show keel/<name>:<path>` and `git diff <base>...keel/<name>`.

**Record nothing beside the sidecar**: no dependency table, no parallel-groups prose, no critical path.
Each is derived from the sidecar, and a second copy drifts.

### The author declares the groups

**Propose a grouping; never decide one.** Whether a step leaves the tree green is a fact about the
work, and only the author knows it. Present the proposed groups with AskUserQuestion, and for each
boundary say in one line why the tree can be green there.

## The gates

The gates are makefile goals that a program runs, in the worker sandbox, after each group and once at
the end: `workflow-serial-gate` (fast: lint and the tests related to the changed files) and
`workflow-final-gate` (everything). Check that the project's makefile has both. If it does not, tell the
user and offer to write them (a step of its own, outside the plan, or a different command for the
user to pass with `--gate` and `--final-gate`). A gate that does not exist stops the run before it starts.

## The check at the end (mandatory)

Pass 3 ends with the validator, never with the sidecar alone. From the project root:

```
keel-plan check <plan path>
```

It reports every structural fault as one line: a step in two groups, a dependency on an unknown step or a
later group, a cycle, a step the prose states and no group holds (or the reverse), a wrong step count, a
step that names a make command, two steps of one stage that write one file, a step with no file list, a
line reference into a file an earlier step writes, a malformed step number. Repair each fault and run it
again. `keel-plan stages <plan path>` shows what a run would do. **The plan is finished when the
validator prints `<plan path>: no fault`.**

## Handoff

When the validator is clean, tell the user in two or three lines what the plan holds (phases, steps,
groups, how many steps run in parallel) and end your reply with the command that runs it, alone in a
fenced code block, with the plan name:

    keel run <plan name>

The user runs it on the host. It prints one line per event and a report with the tokens of every agent at
the end; nothing reaches this session while it runs. Do not offer to run it for them.
