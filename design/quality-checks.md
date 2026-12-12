# Keel quality checks: design

Status: the runner, the `keel checks` commands and the hook are built (steps 1 to 3 of the build plan), for Claude Code in sandboxes. Not built: file rules in the regulator for the protect list, host tools through the broker, Codex and Cursor, check-run logging. Built on 2026-12-11: [Code health](#code-health-the-complexity-check), [Before a run](#before-a-run-the-tool-check), the gate's second look and the new [Failure behaviour](#failure-behaviour) (steps 8 to 11), tested without a sandbox; not yet in a real `keel run`.

Differences from the plan below, found while building:

- The runner is the `keel/checks` package, linked into both `keel` and the sandbox's `host` client; `host --hook` handles `PostToolUse` itself and sends other events to the broker as before.
- `fail_on_output` decides by the output alone and ignores the exit status, because `grep` and `rg` exit 1 when they find nothing.
- The user-level checks file is outside the sandbox's view, so `keel` copies it into the shared agent home (`checks.json` next to `CLAUDE.md`) whenever it changes, and `keel init` copies it again.
- Repeat counters live in the sandbox's temp folder, per session.
- A missing tool, a timeout and an unreadable file are all skipped without blocking. This is replaced by the new [Failure behaviour](#failure-behaviour): a check that cannot run must never count as passed.

Differences found while building steps 8 to 11:

- **Exit code 125** is how a check command says "I could not run" (the code `host` already uses for an unreachable broker). The runner treats it like a missing tool or a timeout: unchecked.
- **No unchecked record.** The gate runs every check again on every file the group changed, so it needs no list from the hook; the hook only stays quiet (with `KEEL_ROLE` set) or tells an interactive agent once, as `additionalContext`, without a block.
- **The tool check is `host check --preflight`**, run by `keel run` in the factory floor, not a `keel checks doctor` on the host: the host's tools say nothing about the sandbox's. `host complexity --doctor` shows the adapters.
- **`host complexity` runs inside the program** that runs the checks (`checks.Internal`), so `keel checks run` measures on the host as well as in the sandbox.
- **Go needs no lizard:** the Go adapter counts lines, parameters and nesting from the syntax tree, and links gocognit as a library (the module now needs `golang.org/x/tools`).
- **No clang-tidy.** It was built as the C adapter, but adds about 440 MB to the image; the limit for one addition is 10 MB, and more needs your approval. C is measured by lizard, with cyclomatic complexity like JS/TS, until a small cognitive measure for C exists.
- **Lizard is 12 MB in the image**: installed without a venv under `/usr/local/lib`, which the sandbox may read (it may not read `/opt`). pygments stays: lizard 1.26 imports it at start, and without it lizard does not run at all. gocognit adds 1.6 MB to `host` (9.8 to 11.4 MB).
- **JS/TS has no cognitive adapter yet**: lizard's cyclomatic complexity stands in. The default standard has `--cyclomatic 10`, which applies only to files without a cognitive measure.

## Purpose

Quality checks are the second part of layer 2 (see `docs/layers.md`), next to the regulator. They are deterministic scripts that run after the agent edits a file and send what they find back to the agent, so it fixes its own mistakes before you see them.

The regulator guides what the agent *runs*. Quality checks guide what the agent *writes*. Both are part of the factory inside the sandbox, not a security boundary.

## Why

- A repeated review comment ("no comments in code", "use `node:` imports", "format this") costs you attention every time and the agent tokens every round trip. A script says it once, instantly, and the same way every time.
- Rules written in `CLAUDE.md` are advice; the model can forget them. A check that runs after every edit cannot be forgotten.
- The loop improves itself: when you give the same feedback twice, you (or the agent) turn it into a new check. The factory needs less of your review over time.

## Reference

- The Software Factory Workshop (`factory-setup/LINTER-HOOK.md`, MIT): a `PostToolUse` hook runs `eslint --fix` on each edited JavaScript file and returns the remaining errors as a `block` decision. Custom rules are ESLint rules, with an example rule and fixer to copy.
- The Evil Martians write-up on agent hooks ("stop writing rules in AGENTS.md"): have the agent write a custom lint rule each time it repeats a mistake; use `--quiet` and stop at the first error to keep output short; protect the linter's own config from the agent.
- [AgentLint](https://pypi.org/project/agentlint/) (severity levels: errors block, warnings add advice) and [claw-hooks](https://github.com/owayo/claw-hooks) (runs formatters and linters on edit, Claude only).

None of them is built for an agent in a sandbox where the toolchain, the host and the agent are in different places. That is the part Keel adds.

## What a check is

A check is a command that runs on one edited file, with a pattern for which files it applies to:

    {
      "checks": [
        { "id": "eslint", "files": ["**/*.js", "**/*.mjs"],
          "run": ["eslint", "--quiet", "{file}"], "fix": ["eslint", "--fix", "--quiet", "{file}"] },
        { "id": "gofmt", "files": ["**/*.go"], "run": ["gofmt", "-l", "{file}"], "fail_on_output": true }
      ]
    }

- `run` is an argument list, not a shell string: no shell, no injection through file names. `{file}` is the edited file.
- Optional `fix` runs first, for tools that repair what they report (formatters, `--fix`). Then `run` reports what is left.
- A check fails when `run` exits non-zero, or, with `fail_on_output`, when it prints anything.
- `timeout` per check, default 20 seconds.
- The file lives at `.keel/checks.json` in the project and, like the regulator's files, has a user-level counterpart that applies to every project. Order: the project's checks, then yours.

## When it runs

A `PostToolUse` hook on the agent's edit tools (for Claude Code: `Edit`, `MultiEdit`, `Write`). Only the edited file is checked, never the tree: that is the gates' job (see below). It is fast enough to run on every edit.

## Feedback to the agent

- A failing check returns a `block` decision whose reason is the check's output, cut to the first 40 lines or 2 KB, with the command that produced it so the agent can run it again.
- A check that fixed things silently says nothing. Output that needs no action costs tokens for nothing.
- If the same check fails on the same file three times in a row, the reason changes: stop retrying, say what is stuck, and ask the user. A loop between an agent and a check burns the budget.
- Severity, later: a check marked `advise` adds a note to the agent's context without blocking.

## Where it runs

This is the main design decision. The sandbox image holds the small runtimes (Node, Go, Python; the rule is a few hundred MB yes, gigabytes no), but not the JDK or the Android toolchain, which stay on the host.

**In the sandbox (default).** The hook program runs the check inside the sandbox. Contained by the sandbox like everything else the agent does, and nothing the project's linter config executes can reach the host. The cost: the tool must exist in the sandbox. Node, Go and Python tools do; a JDK tool does not, and goes through the host (below). Two limits: the sandbox has no package network, so a project's linter and its plugins must already be installed in the project folder on the host (`node_modules`), and native addons built for the host may not load in the sandbox.

**On the host, through the broker (later, per tool).** A broker tool such as `ktlint`, with its own validator like `gradle` and `nmap` have: file arguments inside the sandbox's mounts, no flags that load plugins or rule sets from elsewhere. The upside is the host's JDK. Not offered for linters that run project code: ESLint loads `eslint.config.js` and its plugins, which is JavaScript the agent can edit, and the broker would run it with your rights. That is the known gap of host builds (`docs/security.md`), and checks must not widen it.

Recommendation: build the in-sandbox runner first, and add host tools one at a time, only for linters whose configuration is data.

### The runner

The hook is the `host --hook` that already exists in managed settings. For a `PostToolUse` event on an edit tool it runs the checks itself, inside the sandbox, from `.keel/checks.json`; it does not go through the broker (the budget state is the broker's job and does not apply). Other events go to the broker as today. The `host` client stays small: the runner needs only the standard library, since commands are argument lists and patterns are globs.

## Protecting the checks

An agent that cannot satisfy a check may be tempted to turn the check off. Two protections:

- `.keel/` is mounted read-only in the sandbox (already done for the regulator), so `checks.json` cannot be edited by the agent.
- Linter configuration files (`eslint.config.js`, `.editorconfig`, `detekt.yml`, and so on) are ordinary project files the agent sometimes needs to change. A `protect` list of globs makes the edit tools refuse them with advice ("ask the user to make this change, and say what and why"). That is a file rule, so it belongs to the regulator: its `PreToolUse` check extends from Bash commands to edit tools (`Edit`, `MultiEdit`, `Write`), using path patterns. The decision model stays the same: allow, ask, deny with a reason.

## Writing and maintaining checks

- The agent may draft a new check or a custom lint rule when you repeat a comment. The sandbox instructions say how: write the rule and its test, then give you the `keel checks add ...` command in a copy block. You decide whether it goes in.
- Rules for ESLint, ktlint and similar live in the project, with tests, like the reference's `RuleTester` examples.
- Commands, parallel to `keel regulate`:
  - `keel checks list [--global]` shows the checks in order.
  - `keel checks add`, `remove`, `edit`, with `--global`.
  - `keel checks run <file>` runs the checks for a file, outside any sandbox, to try a check or see why one fails.
  - `keel checks init` writes a starter file from the project's files.

## Relation to gates and the orchestrator

Three kinds of check run at different moments:

- **Quality checks** (this document): one file, after each edit, in seconds. Fast feedback to the agent.
- **Gates** (orchestrator, later): the merged tree after a group of steps, as makefile goals. They prove the tree.
- **CI and pre-commit:** unchanged. They remain the final word for the repository.

Keep each check in the cheapest place that can catch its problem. Slow whole-project checks belong in the gates.

### The gate runs the checks again

At every gate of a `keel run`, the orchestrator runs all quality checks again on every file the group changed, as a program: no agent, no tokens. That closes two holes:

- A file the hook marked *unchecked* (see [Failure behaviour](#failure-behaviour)) is checked once more. Still unchecked or failing: the gate is red.
- The hook fires only on the edit tools. A worker that writes a file with `sed`, a heredoc or a script skips the checks; the gate does not.

A gate that is red because of a check that could not run stops the run with a message to you. It does not start a repair agent: no agent can install a tool or speed up the machine. A gate that is red because of a real finding goes to the repair agent as usual.

## Before a run: the tool check

A check whose tool is missing must not be discovered in the middle of a run. Before it starts any worker, `keel run`:

1. collects the files of all steps from the plan. A new file has its extension before it exists, so this is static: nothing has to be built.
2. finds every check, project and global, whose file patterns match one of them;
3. tests each one in the factory floor's sandbox: the program exists, and for a check with adapters (`host complexity`), an adapter works for each extension.

Anything missing: the run does not start, and the message says what and where, for example "`.c` files in steps 2.1 and 3.4, but `lizard` is not in the sandbox image". The same test is `host check --preflight` and `host complexity --doctor` by hand, in the sandbox.

## Code health: the complexity check

Keel's own answer to CodeScene's code health: one check that holds every worker to a fixed standard of simple, well-structured functions, in any language, without a server or a subscription.

### Principle

- **A worker is measured on what it changed**, never on the whole file. A worker that fixes one line in an old, tangled file must not have to refactor it, or be blocked by problems it did not make.
- **The quality of the code base must not get worse through a worker's work.**
- **The standard is absolute and fixed.** You set the limits; they never move by themselves. Two rules that sound reasonable fail over many runs:
  - *A ratchet* ("every function must stay at or below its last score") only tightens: each small improvement becomes the new ceiling, until the factory is held to scores nobody chose.
  - *A tolerance* ("may get a little worse") only adds up: ten thousand runs of +1, each allowed, turn a clean function into a bad one.

### The rules

| Function | Rule |
|---|---|
| New | Within the standard. |
| Changed, was within the standard | Still within the standard. It may go from 12 to 15 and back; nothing is relative to the last run. |
| Changed, was above the standard | Not worse than before. Once it is within the standard, the row above applies. |
| Not changed | Not looked at. |

"Not worse" makes one edit impossible: adding to an old function above the standard without refactoring it. That is intended, but a worker must not find it out in the middle of a step, because the refactoring is outside its task and often outside its file boundary. So it is caught in the plan:

- **The planning agent** runs the complexity check on the files the plan touches, and for every function above the standard that a step will change, adds a refactoring step before it ("split `sessions` into argument parsing and output").
- **A worker that meets one anyway** reports the step as blocked, with the function and its score. It does not lower the bar.

Old code thus improves only where work happens, as steps you can see in the plan. Whole-code-base scans are separate and occasional, started by you, and feed the planning room ("these ten functions are worth a refactoring plan"). They never run per worker.

### The standard

Set in the check's command in `checks.json`, which the agent cannot edit (`.keel` is read-only in the sandbox):

    host complexity --cognitive 15 --lines 100 --params 6 --nesting 3 {file}

- **Cognitive complexity** (Sonar's measure) is the main one. Unlike cyclomatic complexity it charges for nesting, so a branch in a loop in a branch costs more than three branches in a row, and a flat `switch` counts once. That matches what makes code hard to read.
- **Lines and parameters** come from lizard, for every language.
- The limits are per metric, not per tool: "cognitive 15" means the same whichever adapter measured it.

### Structure

One check, one wrapper, one adapter per language. Workers and projects do not need to know about languages: the core picks adapters by file extension, so a project that mixes Go, TypeScript and C works, and a new language is a new adapter.

    checks.json:  complexity  ->  host complexity --cognitive 15 ... {file}
                                         |
                       core: the `complexity` package, linked into `host`
                         1. pick the adapters for the extension
                         2. run them: functions with metrics
                         3. measure the old version (git show HEAD:<file>) the same way
                         4. keep the functions that changed (git diff -U0 HEAD), match old ones by name
                         5. apply the rules above, print findings with a hint
                                         |
             Go: gocognit (library, built in)         all others: lizard
             cognitive, lines, params, nesting        cyclomatic, lines, params, nesting

An adapter only measures:

    type Adapter interface {
        Name() string
        Extensions() []string // ".go"; ".c", ".h"
        Available() bool      // is its tool in the sandbox?
        Measure(file string) ([]Function, error)
    }

    type Function struct {
        Name               string
        StartLine, EndLine int
        Metrics            map[Metric]int // only the metrics this adapter knows
    }

Everything the adapters share is in the core, written once:

- **Changed lines.** `git diff -U0 HEAD -- <file>`. Workers do not commit and the gate commits each group, so `HEAD` is the state before the worker. An untracked file is new in full.
- **No merging between tools.** Two tools may disagree on where a function starts (closures, for one). Each finding stands alone: "cognitive 23 > 15 in `runStage`". The core never matches one tool's functions to another's.
- **One output** for every language: file, line, function, metric, value, limit, and a hint ("nesting 5: return early or extract the inner loop"), within the runner's 40 lines.
- **An agreed exception:** a `keel:allow-complexity <reason>` comment above a function, for code that scores high but reads easily, such as a table of small closures. The run's report lists every one, so each is seen in review.
- **`--doctor`** lists the adapters and whether each works here; the tool check before a run uses it.

### Adapters

| Language | Adapter | Notes |
|---|---|---|
| Go | gocognit | Also a Go library: compiled into `host`, no extra binary. Counts closures into the enclosing function, with a nesting charge; right for a callback full of logic, too high for a table of small closures (the exception comment). |
| C | lizard, cyclomatic | clang-tidy's `readability-function-cognitive-complexity` was built and removed: 440 MB, over the 10 MB limit. |
| JS/TS | `eslint-plugin-sonarjs` (`cognitive-complexity`) or rust-code-analysis | sonarjs needs ESLint and the plugin installed in the project. rust-code-analysis is one binary for JS/TS, Rust, C/C++ and Python; check how well it is maintained before relying on it. |
| Rust | rust-code-analysis | clippy's `cognitive_complexity` is in the nursery group, which the Rust team considers unreliable, and needs a cargo build. |
| Kotlin, Python | detekt `CognitiveComplexMethod`, complexipy | Later. detekt needs a JVM. |
| All | lizard | Lines and parameters; cyclomatic complexity (with `-Emodified`, a `switch` counts once) where no cognitive adapter exists. Python, about 20 languages. |

Not chosen: SonarQube. It needs a server (Java, about 2 GB), the free edition does not analyse branches, which is all `keel run` produces, and it scans the whole project, not one file. Its rules for JS/TS are available without it through sonarjs.

Not chosen either: behavioural analysis from git history (hotspots, change coupling, knowledge silos, as in CodeScene or Code Maat). It answers questions about people; when agents write the commits, the history mostly mirrors the plans.

### Measured on Keel itself

lizard 1.26.1 and gocognit on Keel's Go code, 2026-12-11, tests left out:

- 560 functions (lizard; 397 for gocognit, which counts closures into their parent), 10,300 lines. Median: cognitive 5, cyclomatic 3, 11 lines, nesting 1.
- Cognitive above 15: 69 functions. Lizard's modified cyclomatic above 15: 38, all of them among the 69. The 31 only gocognit flags are mostly deeply nested code with few branches, such as `plan.driftedLines` (cyclomatic 16, cognitive 42, nesting 5): what the measure is for.
- Plain cyclomatic overcounts Go command dispatch: `main` is 26, 6 with `-Emodified`. `if err != nil` is only 17% of the count.
- The worst are command handlers in `cli/` that parse flags, do the work and print in one function: `sessions` (cognitive 71), `brokerStatus` (59), `keelResume` (48). The usual fix is the same each time: parse into a struct, then one function per job.
- Without the "changed functions only" rule, a worker editing `cli/run.go` would meet six old findings.

## Failure behaviour

A check that cannot run never counts as passed. But it is not the worker's to fix either: it cannot install a tool or speed up the machine.

- **Missing tool:** caught before a run starts (see [Before a run](#before-a-run-the-tool-check)); in a run, it should not happen.
- **A timeout, a command that cannot start, an unreadable file:** the edit is not blocked and the agent is not told, so it spends no tokens. The hook records the file and the check as *unchecked*. The gate runs the check again; still unchecked, the run stops with a message to you.
- **In an interactive session**, where there is no gate, the agent is told plainly: "check X could not run (timeout); tell the user." You are there to fix it.
- A malformed `checks.json`: ignored, with a note in the hook's stderr; `keel checks list` shows the error. Before a run, the tool check refuses to start instead.
- An internal error of the runner is treated like a check that could not run.

## Agent support

- **Claude Code:** `PostToolUse` with a `block` decision. Already the hook mechanism Keel uses.
- **Codex and Cursor:** to be verified. Both have hooks in recent versions; whether an edit hook can return feedback to the agent has not been checked.

## Build plan

1. **Runner and format.** `.keel/checks.json` parsing, glob matching, argument substitution, timeout, output cut, repeat counter, in the `host` client, with tests (the `host` package has none yet).
2. **Hook wiring.** Register `PostToolUse` for the edit tools in managed settings; `host --hook` dispatches by event. Test in a real sandbox with a check that fails and one that fixes.
3. **`keel checks` commands**, with the user-level file and shell completion.
4. **Tools in the sandbox.** Node, Go and Python are in the image. Check that a host-installed `node_modules` works in the sandbox for common linters (ESLint, Prettier), and decide how dependencies get installed (open question).
5. **File rules in the regulator**, for the protect list.
6. **Host tools** through the broker, one at a time, with validators.
7. **Codex and Cursor.**
8. **Checks that cannot run never pass.** The *unchecked* record in the hook, the check re-run at every gate, the stop without a repair agent.
9. **The tool check before a run**, and `keel checks doctor`.
10. **The complexity check.** The `complexity` package with the core rules and tests; adapters for Go (gocognit as a library) and lizard, then cognitive adapters for JS/TS and C that fit the 10 MB limit; lizard in the image; a starter entry in `keel checks init`.
11. **The refactoring step in planning:** the planning agent's instructions and the plan template.

## Open questions

- How do a project's dependencies get into the sandbox? The runtimes are in the image, but `npm install` and `go get` need a package network the sandbox does not have. Options: install on the host (works for pure-JavaScript linters, may fail for native addons), allow the package registries in the network policy (a security decision, since a package can run install scripts), or a registry mirror through the broker.
- Does a `--fix` that rewrites a file the agent just edited confuse the agent's own view of the file? The reference relies on it working; test it with Claude's edit tool before committing to it.
- Should the check's runs be logged so you can see how often checks fire and whether the next edit fixes them? That would give a number for "less review". The sandbox's `.keel` is read-only, so the log would go to the agent home, which is writable.
- Does `advise` severity earn its place, or is block-or-nothing simpler?
- Complexity: start the limits at cognitive 15, 100 code lines (decided: 60 was too tight; blank lines and comments do not count), 6 parameters, nesting 3, or tighter for new code? Keel's own code says 15 is strict for `cli/` and fine elsewhere.
- Complexity: is "not worse" for a function above the standard enough, or should a worker that rewrites most of such a function bring it within the standard? Start with plain "not worse".
- Complexity for JS/TS: sonarjs (in the project's ESLint) or rust-code-analysis (one binary, maintenance unclear)?
- Matching old and new functions by name fails on a rename. A renamed function above the standard then counts as new and must meet it, which is strict but safe. Good enough?

## Squeezing is not splitting

In trial 2 (fifth part) the line limit refused one edit per build, and all three agents got back
under it by joining a multi-line call into one 112 to 149 character line. The hint for the line
limit now says so: split the function; joining lines does not count, and a line is at most 120
characters. Projects with eslint add `max-len` at 120 so a squeezed line is refused as well.
