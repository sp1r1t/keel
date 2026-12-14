---
title: Plans and runs
summary: Plan a change with an agent, then execute the plan with worker agents on the host, and review a branch
order: 17
commands: [keel plan check, keel plan stages, keel run, keel run status, keel run clean, keel worker run]
related: [layers, regulator, checks, sandboxes, accounts, budget, files, agent-homes]
---

For a change bigger than one sitting, Keel splits the work in two. You and an agent **plan** the change in an ordinary interactive session. Then `keel run` **executes** the plan on the host with several worker agents and leaves a git branch for you to review. This is the orchestration part of layer 2 (see [layers](layers.md)): it is the factory at work, not a security boundary. The sandbox still contains every agent.

## Why two phases

- **Planning is a conversation**, so it stays in your interactive agent: research, questions, decisions. It costs full price, and it is where the money is best spent, because every worker inherits the quality of the plan.
- **Execution is mechanical**, so it is a program, not an agent. `keel run` decides who works when, runs the tests between steps, and records what happened. It costs no tokens itself, and nothing it does lands in your agent session. A session that coordinated workers would re-read every worker's output at full price on every later turn.
- **Workers are small.** Each one gets one step, may write only that step's files, and has its own token budget (see [budget](budget.md)).

The design follows the Software Factory Workshop's workflow tooling. Whether it saves as many tokens as claimed there has not been measured with Keel yet.

## Planning

Three slash commands are in every sandboxed Claude, put there by `keel init` (see [agent homes](agent-homes.md)):

- `/impact-analysis [plan]`: reads the plan file and the code, checks the plan's claims against the source, and asks you only the questions worth asking: those whose answer changes what you see or the plan's shape, that the brief, the code and common practice do not settle, and whose options you can judge. It decides the rest itself and lists each decision with its reason under *Decided without asking*, so you can object. It writes an `## Impact Analysis` section into the plan: clarified requirements, the decisions it made, functional gaps with examples, affected files, risks, how the project is verified. It states what must change, not how.
- `/plan-execution <plan>`: proposes a phase outline for your approval, then writes the `## Implementation Plan` (the steps) and the sidecar, proposes the groups for your approval, and checks the result with `keel-plan check` until it is clean. It ends with the `keel run` command alone in a copy block.
- `/simplify [base]`: reviews the whole body of work on the branch, not the last edit: missed simplifications, code worth sharing, code that is now dead, leftovers from earlier attempts, and shortcuts to do properly. It applies them without changing behaviour, runs the tests of what it touched, and lists what it changed and what it left. `keel run` runs it after the last group as a post-plan hook (see below).

A plan is three files with one name, in the project's `plans/` folder:

- `plans/<name>.md`: the prose. Each step says what to do, which files it creates, modifies and deletes (its **file boundary**), and how to verify it.
- `plans/<name>.plan.json`: the groups and dependencies.
- `plans/<name>.progress.jsonl`: written by `keel run`, never by hand. Commit all three.

The sidecar is one JSON object:

```json
{
  "groups": [
    { "name": "A", "steps": ["1.1", "1.2"] },
    { "name": "B", "steps": ["2.1"] }
  ],
  "dependencies": { "2.1": ["1.1", "1.2"] }
}
```

- A **group** is the smallest set of steps after which the whole tree should be green. A gate runs after each group, so the groups are the gate placement.
- Inside a group, steps that wait for nothing in the group run at the same time. Steps that share a file, or where one imports what another creates, need a dependency.
- A step names its tests, never a line number of a file another step writes. A step never names a make command: the gates run those.
- An optional `"branch": "<name>"` puts the plan on `keel/<name>` instead of `keel/<plan>` (see [branches](#branches)).

### Checking a plan

```
keel plan check <plan>
```

Reports every structural fault, one line each, and exits 1 if there is one: a step in two groups, a dependency on an unknown step or on a later group, a cycle, a step with no files, two parallel steps writing one file, a make command in a step, a wrong step count, a step the prose and the sidecar disagree about. `keel run` runs the same check first. `keel plan stages <plan>` shows the groups and stages a run would execute. Inside a sandbox, `keel-plan check <plan>` does the same.

## Running

```
keel run <plan>
```

`<plan>` is a path or a name for `plans/<name>.md`. The run:

1. checks the plan, and leaves out steps the progress file records as complete;
2. puts the plan's branch in its **worktree** (`<repo>-keel-runs/<branch>`, next to your repository): `keel/<name>`, or the branch the plan names (see [branches](#branches)). It copies the project's `.keel/regulator.json` and `.keel/checks.json` and the plan into it (the plan under `.keel/plan`, read-only for agents). Every plan on that branch uses the same worktree;
3. uses the branch's **factory floor** (see [sandboxes](sandboxes.md)), creating it the first time, with the logins of the accounts it needs attached together, and checks there that every [quality check](checks.md) the plan's files need can run. If a tool is missing, the run does not start, and says what to install;
4. runs each group's stages in order: one worker agent per step, at the same time up to `--parallel`, each allowed to edit only its step's files (see run modes below for one agent per group or per plan);
5. after each group runs the **gate**, started by the program in the factory floor: the quality checks again, on every file the group changed, and a makefile goal. Green: the group is committed to the branch. A check that could not run stops the run, because no agent can fix that. Red: one repair agent is started, steps it names are sent back, and the gate runs again, twice at most, then the run halts;
6. after the last group the **post-plan hooks** run: one agent per hook, in order, with the slash command's text as its task. By default that is `/simplify`. A hook may change only the files the run's steps owned and reports what it changed and left, in the report's *Hook* section. `--no-hooks` skips them for one run. With hooks, the last group is gated and committed first like the others, so the hooks' edits get a commit of their own (`keel run <name>: post-plan hooks (/simplify)`) that you can review apart. Then runs the **final gate**, which also judges the hooks' changes, then the **check agent**: a read-only agent that tries to refute the claim of every step ("held", "not held", "not provable") and checks that the plan agrees with itself;
7. prints a report and writes it to `plans/<name>.report.md` (`keel run report <plan>` shows it again; on a terminal it is wrapped to the window, with a mark per step and claim, ✓ done, ! something to look at, ✗ not done or not held, and the cost in aligned columns). The worktree stays on the branch for the next plan.

Keel never pushes. Review with `git log main..keel/<name>` and `git diff main...keel/<name>`, then merge with `keel branch merge` (below).

### Branches

A branch is the unit of work, not a plan. Each `keel/` branch has its own worktree (`<repo>-keel-runs/<name>`) and its own factory floor, and several plans can run on it one after another.

- **Which branch.** `keel/<plan>` by default. A plan joins another branch through its sidecar (`"branch": "login"`, without `keel/`) or `keel run <plan> --branch login`. `/plan-execution` asks when `keel/` branches exist.
- **Where it starts.** A new branch starts at the project folder's current commit and remembers the branch checked out then (usually `main`) as its base. A branch that exists is continued from its tip.
- **The planning room stays on the project folder.** It reads every branch through git, without a worktree: `git log main..keel/login`, `git diff main...keel/login`, `git show keel/login:src/app.js`. A branch can't be checked out there while its worktree has it, so the two places can't drift apart.
- **Nothing is recreated per plan.** The second plan on a branch starts its workers in seconds, with the same mounts, policy, accounts and regulator rules. Branches don't share files, and each has its own sandbox.
- **A halted run** leaves uncommitted work in the branch's worktree. Run the halted plan again to continue it, or drop the branch.

`keel branch` lists the branches, with how far each is ahead of and behind its base, the plans that ran on it, and any work a halted run left.

`keel branch merge <name>` brings a finished branch into its base with a fast-forward. No commit is rewritten: the base gets the branch's commits as they were made and gated.

1. If the base moved on since the branch started, it merges the base into the branch, in the branch's worktree (one merge commit, "Merge main into keel/login"). If it didn't move, nothing happens here. A conflict stops it and leaves everything as it was; resolve it in a plan on the branch, or by hand in the worktree.
2. It runs the final gate (`make workflow-final-gate`, `--final-gate` for another) in the branch's factory floor, so the combination is tested before the base sees it. Red: the merge commit is undone and nothing is merged.
3. It fast-forwards the base to the branch. When the base is checked out in the project folder, git moves its files too, so the folder must have no uncommitted changes. A base checked out in another worktree is refused.
4. It removes the worktree, the factory floor and the branch, whose commits are now in the base. `--keep` keeps them.

`--into <branch>` merges into another base. `keel branch drop <name>` removes a branch with its worktree and factory floor; it refuses a branch with commits not in its base, or with uncommitted work, unless `--force`.

`keel run clean [<folder>]` removes every branch worktree and factory floor of the project, for example to pick up a new image. The branches stay. `keel run <plan> --clean` removes only the plan's branch worktree and floor after a completed run.

### What the project needs

- **A setup** for what git does not hold, in `.keel/setup`: one shell command per line, for example `npm ci`. The factory worktree is made from git, so without it a project's `node_modules` is missing and the run does not start. `keel run` runs the setup in the worktree, on the host, before the tool check, and again only when the setup or a dependency file (`package.json`, `package-lock.json`, `go.sum` and the like) changes. Because it runs outside the sandbox, it runs only while those files are as you committed them: if the branch changed one, the run stops and asks you to review and commit the change first, so an agent's lock file never runs install scripts on your machine. `keel checks init` proposes the setup from the lock file it finds.
- **A first commit**: the plan's branch starts at the repository's current commit, so a repository without one cannot run a plan.
- **Gate goals** in the makefile: `workflow-serial-gate` (fast: lint and the tests related to the changed files) and `workflow-final-gate` (everything). `keel checks init` writes them for Node, Go, Python and Rust. Other commands: `--gate "<command>"` and `--final-gate "<command>"`. A missing goal stops the run before it starts.
- **Regulator rules** only for commands the standard rules do not cover (see [regulator](regulator.md)): the standard rules already allow the usual editing, formatting, build and test commands. A worker has nobody to ask, so a command no rule allows is refused; the report lists those commands in "Refused for lack of a rule" with one line that allows them in the project. `/plan-execution` lists the commands that are not allowed yet.
- **Environment variables** the project's tools need, in `.keel/env`, one `KEY=VALUE` per line. A container image sets these in its Dockerfile; a Keel sandbox does not know the project, so the project names them. For example, jest on ES modules needs `NODE_OPTIONS=--experimental-vm-modules`. `keel start`, the workers and the gates all get them.
- **A toolchain in the sandbox.** The image has Go, Node and Python. The sandbox has no package network, so dependencies must already be on the host in the project folder.

### Roles

Agents started by a run have a role, set in their sandbox as `KEEL_ROLE`, and the regulator applies extra rules to it (see [regulator](regulator.md)):

- **worker**: one step. No make goal, no git command that records. It writes the failing test first, runs only its own verification, reports a defect outside its files instead of fixing it, and answers a fixed record: status, summary, files written, and any deviation, blocker or carry-forward defect.
- **gate** (repair agent): started only when a gate is red. It fixes what is small or names the steps to send back.
- **check**: read-only. It never gets the edit tools.

Workers that find their files already written (after a halt) verify them and say done.

Every agent starts lean, because its start-up context is paid again on every turn:

- **Tools**: only the role's built-in tools. Workers and the repair agent get Bash, Read, Edit, Write, Grep and Glob; the check agent gets Bash, Read, Grep and Glob. Claude Code's other tool definitions would add about 14,000 tokens to every agent.
- **System prompt**: a short frame and the role's instructions replace Claude Code's own system prompt, which is written for an interactive session with a person. The project's `CLAUDE.md` still loads.
- **Permission mode**: bypass. Claude Code's own prompts and shell checks stand down, and the regulator decides every shell command alone.
- **Prompt cache**: the 5-minute cache, not the 1-hour cache Claude Code gives a main session; it costs less to write, and an agent's turns are seconds apart.

A worker starts with about 10,000 tokens of context, against about 23,000 before. Keel's shared sandbox instructions still load: Claude Code cannot leave out a managed instructions file.

### Accounts

Several accounts can be attached to one factory floor, and each agent picks its account per call:

```
keel run <plan> --account work --check-account personal
```

`--account` is for the workers and the repair agent, `--check-account` for the check agent. With neither, the default account does everything (see [accounts](accounts.md)). Using more than one account is your decision; Keel does not judge it.

### Stopping and resuming

A halted run (a step that did not finish, a gate still red after two rounds, a blocked repair agent, `--max-usd` reached, Ctrl-C) leaves its work in the worktree. Fix the cause and run the same command again. A step counts as complete only when its worker said done, the gate of its group was green, and no later check agent claim says it does not hold. All of that is read from the progress file, so a resume needs nothing else.

```
keel run status <plan>
```

shows which steps are complete and how the last run ended.

### Options

- `--account <a>`, `--check-account <a>`, `--profile <p>` (broker profile of the sandboxes, default `android`).
- `--mode <m>`: how much one agent carries, see run modes below. `step` (default), `group` or `plan`.
- `--parallel <n>`: workers at the same time, default 3; `--mode step` only.
- `--model <m>`, `--check-model <m>`, `--effort <e>`, `--check-effort <e>`.
- `--gate <command>`, `--final-gate <command>`.
- `--max-usd <n>`: stop starting agents once this much was spent, at list price. A subscription is not charged that; it is a measure of size.
- `--branch <name>`: run on `keel/<name>` instead of the sidecar's branch or `keel/<plan>`.
- `--clean`: afterwards delete the branch's worktree and factory floor. The default is to keep both.

### Run modes

The mode decides when a fresh agent session starts. Everything around the agents stays the same: the gates run by the program, the repair agent, the file boundary, the regulator, the quality checks and the check agent at the end.

- `step`: one agent per step, the steps of a stage at the same time. Each agent starts with only its step, so its context stays small, but every agent pays its start-up again and reads the code it needs again.
- `group`: one agent per group. It carries the group's steps in order, may write the files of all of them, and answers one record for each step.
- `plan`: one session for the whole plan. It carries the first group; after the gate is green and the group is committed, the same session is continued with the next group, so it keeps what it read. Its context grows with every group.

A step that a red gate sends back is given to a fresh agent in every mode.

### Post-plan hooks

A post-plan hook is a slash command that `keel run` gives to one agent after the last group, before the final gate, so the gate and the check agent judge its changes. It is one of Keel's commands (`simplify`) or a command of the project in `.claude/commands/<name>.md`, which is how you add your own. `$ARGUMENTS` in its text becomes the commit the run started from.

- `keel run hooks` lists the hooks that are on, in order, and where that is set.
- `keel run hooks on <command>` and `keel run hooks off <command>` turn one on or off for the project, in `.keel/run.json` (commit it so it travels with the project). With `--global` they change the setting for every project without one, in `run.json` beside Keel's config.
- Without any setting, `/simplify` is on.
- `keel run <plan> --no-hooks` skips them for one run.

## Reading the result

The report lists each step with the worker's own account of it, the check agent's claims with evidence, and the tokens of every kind of agent. The progress file has one line per event and is the audit trail. Treat the check agent's answers as a second opinion: "held" means it found evidence and could not refute the claim, and "not provable" is a gap that it shows rather than hides.

## Limits

- **The shared tree.** Workers in one stage write into the same worktree. A worker may see a sibling's half-written file and fail its own verification; it then reports a carry-forward defect and does not touch the file. Declare a dependency when one step's code uses another's.
- **Gates run in the sandbox**, so a project whose tests need packages from the network cannot pass its gate yet.
- **No Codex or Cursor workers yet**, and no leading gate on a restart after a halt.
- **Guidance, not protection.** A worker can still run any shell command the regulator allows, and the file boundary only stops the editor tools. The sandbox's mounts are the limit.
