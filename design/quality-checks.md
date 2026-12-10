# Keel quality checks: design

Status: the runner, the `keel checks` commands and the hook are built (steps 1 to 3 of the build plan), for Claude Code in sandboxes. Not built: file rules in the regulator for the protect list, host tools through the broker, Codex and Cursor, check-run logging.

Differences from the plan below, found while building:

- The runner is the `keel/checks` package, linked into both `keel` and the sandbox's `host` client; `host --hook` handles `PostToolUse` itself and sends other events to the broker as before.
- `fail_on_output` decides by the output alone and ignores the exit status, because `grep` and `rg` exit 1 when they find nothing.
- The user-level checks file is outside the sandbox's view, so `keel` copies it into the shared agent home (`checks.json` next to `CLAUDE.md`) whenever it changes, and `keel init` copies it again.
- Repeat counters live in the sandbox's temp folder, per session.
- A missing tool, a timeout and an unreadable file are all skipped without blocking.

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

## Failure behaviour

- The tool is not installed, or the command cannot start: skip, no block. Note it once per session in the agent's context only if the check is marked `required`.
- A timeout: skip with a short note, no block.
- A malformed `checks.json`: ignored, with a note in the hook's stderr; `keel checks list` shows the error.
- Never block on an internal error of the runner.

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

## Open questions

- How do a project's dependencies get into the sandbox? The runtimes are in the image, but `npm install` and `go get` need a package network the sandbox does not have. Options: install on the host (works for pure-JavaScript linters, may fail for native addons), allow the package registries in the network policy (a security decision, since a package can run install scripts), or a registry mirror through the broker.
- Does a `--fix` that rewrites a file the agent just edited confuse the agent's own view of the file? The reference relies on it working; test it with Claude's edit tool before committing to it.
- Should the check's runs be logged so you can see how often checks fire and whether the next edit fixes them? That would give a number for "less review". The sandbox's `.keel` is read-only, so the log would go to the agent home, which is writable.
- Does `advise` severity earn its place, or is block-or-nothing simpler?
