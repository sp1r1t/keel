# Keel orchestrator: design

Status: step 1 of the build plan is built: the `keel/plan` package (step reader, sidecar reader, stage derivation, all 13 checks of the reference validator) and `keel plan check|stages <plan>`. Step 2 is built too: regulator roles (`KEEL_ROLE`: worker, gate, check) and the file-boundary hook (`KEEL_ALLOWED_FILES`, package `keel/boundary`). Step 3 (`cli/worker.go`, `keel worker run`) and steps 4 and 5 (`keel run`: worktree, stages, gates with a repair agent, commits, check agent, progress file, report) are built and were run live on a three-step demo plan, including a halt and a restart. Not built: the planning commands, Codex workers, a leading gate on restart, run-time measurement against a single session. Written after reading the Software Factory Workshop's workflow tooling (`factory-setup/ORCHESTRATOR.md`, `WORKFLOW.md`, `workspace/.claude/workflow/README.md`, the `/execute` and `/plan-execution` commands and the three `workflow-*` agent definitions) and surveying open-source orchestrators.

## Purpose

The orchestrator is the third part of layer 2 (see `docs/layers.md`), next to the regulator and the quality checks. It runs a plan that is already decomposed into steps: a program, not a model, decides who works when. Agents only do the steps.

The goal is the same as the rest of the factory: fewer tokens, better code, and you supervising instead of commanding.

## What the reference does

- A plan is three files with one name: the prose (`plans/<name>.md`, written with `/impact-analysis` and `/plan-execution`), a sidecar (`.plan.json`: ordered groups plus a dependency map) and an append-only progress file (`.progress.jsonl`).
- Every step names its files in three lists (create, modify, delete). That list is the step's file boundary.
- A validator finds structural faults before anything runs: a step in two groups, a cycle, a dependency on a later group, two steps of one stage writing the same file, a step with no files, a step naming a `make` command.
- A generator writes a workflow script. Groups run in order. Inside a group, steps run in stages derived from the dependencies; one stage runs in parallel, one worker agent per step, all in the same working tree.
- After each group, a gate agent runs one makefile goal (`workflow-serial-gate`: lint plus tests related to changed files). After the last group, a final gate runs everything. A red gate repairs small problems or sends named steps back.
- A check agent runs last, read-only. It tries to refute each step's claim ("held", "notHeld", "notProvable") and checks that the plan agrees with itself.
- The progress file is written only by a program, from what the agents answered. A step is complete only when its worker said done, its group's gate was green and no later check said notHeld. That makes resume exact.
- The regulator knows roles (worker, gate, check) and refuses each role the commands it should not run.
- Claimed result: about 80 percent fewer tokens than one long session. Nobody has measured it independently; treat it as a hypothesis to test with Keel's own token counts.

The ideas worth keeping: plan as data, file boundaries, validation before spending tokens, gates between groups, a separate refuting check, progress derived by a program, resume by progress file.

## What others do

- Bernstein, Microsoft Conductor, Orkestra, orc and similar tools: deterministic Python or YAML schedulers around agent CLIs. Same idea, no sandbox, no budget, no host broker. Bernstein claims 40 percent fewer tokens by not using a model for scheduling, which is the same insight as the reference.
- StrongDM's "dark factory" (Attractor): holdout scenarios the building agents never see, used to judge the result. Interesting for the check step, but it needs a large scenario suite; park it.
- All claims are self-reported. None of them runs agents in a hard sandbox with a budget, which is what Keel already has.

## Where Keel differs

Keel already has the hard parts, so the orchestrator is smaller than the reference's.

- **The orchestrator runs on the host, in Go, as `keel run <plan>`.** Not inside an agent session. The reference needs a model-driven `Workflow` tool; Keel does not.
- **Workers are production floors** (`kind: worker`, already designed): created for one step, `claude -p`, 10 percent token budget, 2 subagents, deleted when done. A runaway worker is capped by the budget, not by trust.
- **One git worktree per run**, mounted read-write into every production floor of that run, as in the reference (disjoint files, one shared tree). This keeps the merged tree trivially available to the gate. Per-production worktrees with merging stay an option if file boundaries prove too tight.
- **File boundaries are enforced.** The reference only tells the worker its boundary. Keel passes the allowed files to the sandbox (`KEEL_ALLOWED_FILES`) and a `PreToolUse` hook on Edit, Write and MultiEdit denies other paths with advice ("report it as a carry-forward defect instead"). Still guidance, not security: the sandbox mount is the hard limit.
- **Gates are not agents.** A gate is `make <goal>` run by the orchestrator (in a sandbox or through the broker), read by a program. A model is only started when the gate is red, to repair or to name the step to rework. The reference spends a high-effort agent on every green gate.
- **The check agent stays an agent**, read-only, started once at the end, in a sandbox with a read-only mount.
- **Worker commands use the regulator with a role**: `workflow-worker` may run its own tests and linter, never `make`, never git commands that record. Roles are the missing regulator feature; they come with this.
- **Quality checks run inside workers already.** The per-edit checks (formatting, lint) mean a worker rarely finishes with a lint failure, so gates mostly find integration problems.
- **Progress file** is the same idea: append-only JSONL, written by the orchestrator only, one line per agent result, last line wins.

## Accounts and agents per role

The orchestrator is the natural place to use Keel's accounts. Each production floor mounts the agent home of the account chosen for it, so:

- a run, a role or a single step can name an account (`--account`, or a `roles` section in a run config): workers on one, the check agent on another;
- a parallel stage can spread its workers over several accounts, and a worker that hits an account's usage window can be retried on another;
- a role can use another model or another agent CLI (Codex has budget hooks already), for example a cheap model for workers and a strong one for the check.

Defaults: one account for the whole run, the one `keel start` would use. Spreading is opt-in and your choice; Keel does not judge it.

### The launcher

Checked against Claude Code 2.1.339: `claude -p` accepts everything a worker launch needs.

- `--output-format json` with `--json-schema` for the structured answer (worker, gate repair and check schemas);
- `--agent` or `--agents` to load a role definition, or `--append-system-prompt` for the role text;
- `--model`, `--effort`, `--permission-mode`, `--allowed-tools` and `--disallowed-tools` per role;
- `--max-budget-usd` as a second cap next to Keel's token budget hook;
- `--session-id` so the orchestrator knows each worker's session for the report;
- `--no-session-persistence` for throwaway agents such as gate repairs.

Keel still validates the answer itself and retries once on a malformed one.

## The plan format

Keep the reference's format nearly as is, so its commands and plans stay usable:

- `plans/<name>.md` with an `## Implementation Plan` section; steps as `#### Step N.M: Title` with `Files to create`, `Files to modify`, `Files to delete`.
- `plans/<name>.plan.json` with `groups` and `dependencies`, step numbers as text.
- `plans/<name>.progress.jsonl`.

The validator is ported to Go with the same faults (11 in the reference). It runs in `keel run` before anything starts and as `keel plan check <plan>`.

Writing plans (`/impact-analysis`, `/plan-execution`) is conversational and model-driven; it stays as slash commands in the shared agent home, adapted to Keel. The orchestrator only consumes the result.

## The launcher (built)

Differences from the plan above, found while building:

- **One production floor for each project, kept between plans (not for each step, not for each run).** The production worktree is one fixed folder, `<repo>-keel-runs/<repo>`, so the sandbox keeps the same mounts and permissions; a plan only switches the branch (`keel/<name>`) in it, and refuses to switch over uncommitted work of a halted run. After a completed run the worktree is detached so the branch is free. `keel run clean` or `--clean` removes worktree and sandbox. The sandbox is created once (budget kind `worker`, registered with the broker) and every agent of the run is a separate `openshell sandbox exec` in it, each with its own `KEEL_ROLE`, `KEEL_ALLOWED_FILES` and session. That saves a sandbox start for every step. Several accounts can be attached to one sandbox: each account gets its own provider with its own variable name (`KEEL_CLAUDE_TOKEN_<ACCOUNT>`), and an agent picks its account per call by passing that account's placeholder as its login. Verified with a real and an invalid account in one sandbox. `keel run --account` and `--check-account` use it. `keel start` still attaches one login at a time with the shared variable name.
- The agent is `claude -p --output-format json --json-schema <schema> --session-id <uuid> --permission-mode acceptEdits --append-system-prompt <role text>`. The result carries `structured_output`, `session_id`, `usage`, `total_cost_usd`, `num_turns` and `permission_denials`; the launcher returns them with the answer, and the answer is validated again by Keel.
- A run has no person to ask, so a shell command that no rule allows is refused. A project must allow its own test and lint commands (`keel regulate add allow ...`) before a worker can verify anything; the number of refused tool calls is part of the result.
- A timeout stops the `openshell` client; whether the agent process inside the sandbox stops with it is not verified.
- `openshell sandbox exec` ignores the image's `ENV PATH`; Go is linked into `/usr/local/bin` in the image for that reason (found by the first live run).
- Gates run in the production floor, by the program, with the project's make goals. A red gate starts one repair agent (role gate); the steps it names are sent back; two rounds at most.
- After each green group the orchestrator commits the worktree to `keel/<plan>` (`.keel` excluded, hooks off). A halted run leaves its work in the worktree; `keel run <plan>` again continues, and workers find their files already written.

## The run

1. Validate the plan. Faults: print them, start nothing.
2. Read the progress file; drop completed steps.
3. Create the run worktree (a branch `keel/<plan>-<run id>`).
4. For each group: for each stage, start one production floor per step in parallel (bounded by a `--parallel` limit and by the usage window). Prompt = the full step body, its file boundary, the files siblings write, the rule to report rather than work around.
5. Collect each worker's structured answer (`status`, `summary`, `filesWritten`, `deviation`, `blocker`, `carryForwardDefect`). A worker that dies or runs out of budget is `notDone`; it is retried once, then the group halts.
6. Run the gate goal. Green: next group. Red: start one repair agent with the output; it fixes small problems or names steps to send back (at most two rework rounds per group), otherwise halt.
7. After the last group: the final gate, then the check agent.
8. Print a report: steps done, deviations, blockers, claims not held, tokens used per agent and in total. Leave the branch for you to review and merge. Keel never merges or pushes.

A halt is a normal outcome: the progress file lets `keel run <plan>` resume without redoing finished steps.

## Budget and cost

- Each worker has its own 10 percent budget. The run has a ceiling too (`--budget`), so a plan cannot silently spend the window.
- Token use per agent is already measured by the budget hook; the run report sums it. That gives the number the reference only claims: tokens per plan, compared with doing the same change in one session.
- The orchestrator itself costs no tokens.

## Supervising

- `keel run` prints one line per event (step started, step done, gate green or red) so Happier shows progress on the phone.
- `keel run status <plan>` prints where the plan stands, from the progress file.
- A step blocked by the regulator or the budget reports it in its answer; the report lists these so you can add the rule or raise the limit once, for the next run.

## Build plan

1. **Plan package:** parser for steps and file lists, sidecar reader, stage derivation, validator with the reference's faults, tests. `keel plan check`.
2. **Regulator roles and file boundary hook:** `KEEL_ROLE` and `KEEL_ALLOWED_FILES`, role rules for worker, gate and check.
3. **Worker launcher:** start a production floor from the CLI with a brief, mount the run worktree, collect a JSON answer, delete it. Needs the open question below.
4. **The run loop:** groups, stages, parallelism, gates as makefile goals, rework, progress file, resume.
5. **Check agent and report.**
6. **Slash commands for planning** adapted from the reference.
7. **Measure:** run one real plan, compare tokens with a single session.

## Open questions

- Can `keel` start production floors without a main agent's help? Yes from the host, since the CLI already creates sandboxes; the open question in `DESIGN.md` (a main agent starting workers itself) is a different feature and is not needed here.
- Where does the gate run? In a sandbox with the toolchain (consistent with the checks) or on the host through the broker (has the real dependencies, but runs project code on the host, which Keel avoids). Leaning to a sandbox, which needs the dependency question from the quality checks solved.
- Is one shared tree enough? Workers on disjoint files rarely collide, but `package.json`, lockfiles and generated files are shared by nature. The validator already refuses two steps in one stage writing the same file; lockfiles need a rule.
- Does a plan format written for Node projects fit Go and Android work? The format is language-neutral; the gate goals are the project's own makefile.
- Android and device work (`adb`, emulators) cannot be a parallel worker without device claims; such steps go in their own serial group.
