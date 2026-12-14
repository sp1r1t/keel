---
title: Quality checks
summary: Commands that run on every file a sandboxed agent edits, and send what they find back to it
order: 16
commands: [keel checks list, keel checks add, keel checks remove, keel checks edit, keel checks run, keel checks init]
related: [layers, regulator, sandboxes, files, quality]
---

A quality check is a command that runs on a file right after a sandboxed agent edits it. If it fails, its output goes back to the agent, which fixes the file before going on. It is part of the factory, not a protection: the sandbox contains the agent, and a check only helps it write better code (see [layers](layers.md)).

Typical checks are the tools you already run: ESLint, Prettier, `gofmt`, a banned-word search. Any command that takes a file can be a check.

## What happens

1. The agent edits a file (`Edit`, `MultiEdit` or `Write`).
2. The checks whose file patterns match run on that file, inside the sandbox, one after the other.
3. If one fails, the agent gets a message with the check's name, the command, and the output cut to 40 lines or 2 KB, and is told to fix it.
4. A passing check says nothing.
5. After 3 identical failures in a row on a file, the message changes: stop retrying, say what is stuck, and ask you. A loop between an agent and a check would only burn its budget.

A check that cannot run never blocks the agent, and never counts as passed either. That is a check whose tool is missing, that takes longer than its timeout, or that exits with code 125 (which means "I could not run"):

- An agent of `keel run` is not told: it cannot fix a tool. The gate runs every check again on the group's files and stops the run if one still cannot run. Before that, `keel run` does not start at all when a check that the plan's files need cannot run in the sandbox.
- An interactive agent is told once per session, so that it tells you.

## Setting up

    keel checks init

is the one setup command of a project for plans and runs. From what it finds, it writes:

- `.keel/checks.json`: ESLint and Prettier in `node_modules/.bin`, a Go module, the code health checks (complexity, duplication, and dead code at the gate), and for Kotlin the formatter `ktformat`;
- `.keel/setup`: the install command for `keel run`'s worktree (`npm ci`);
- the gate goals `workflow-serial-gate` and `workflow-final-gate` in the makefile (created if there is none), for Node, Go, Python and Rust. Goals that exist are never changed.
- the toolchain's generated folders in `.gitignore` (created if there is none): `node_modules/` for Node, `target/` for Rust, `__pycache__/`, `.venv/` and `.pytest_cache/` for Python. Entries that exist are kept.

Run again, it keeps what exists and adds only what is missing. `keel start` in a git project without `.keel/checks.json` offers to run it. Or add checks yourself:

    keel checks add nofoo --files "src/**/*.js" --fail-on-output -- rg -n TODO {file}

- `--files`: comma-separated globs. `*.go` matches the file name anywhere; a pattern with a slash matches the whole path, and `**` stands for any number of folders.
- After `--` comes the command as an argument list. It runs without a shell, in the project folder; `{file}` is the edited file, relative to the project.
- The check fails when the command exits non-zero. With `--fail-on-output` it fails when the command prints anything instead, whatever its exit status. Use that for tools that print findings and exit 0 (`gofmt -l`) or exit 1 when they find nothing (`rg`, `grep`).
- `--timeout <seconds>`: default 20, at most 300.

In the file, a check can also have `"when": "gate"`: it then does not run after each edit, only once at each gate of a run, with `{files}` standing for all the group's changed files it applies to (deleted ones included). That is for checks of the whole change, such as dead code: in the middle of a step a new function may not have its caller yet. A formatter cannot be a gate check. A check can also have `"fix"` (`--fix`), a command that runs first, for tools that repair what they report (`eslint --fix`, `prettier --write`), and `"exclude"`, globs of files to skip.

## Formatters are required

All code is always formatted the same way. A check marked `"format": true` (`--format`) is a formatter: it runs before the other checks, and its fix formats the file on every edit. Every code file needs one: `keel run` refuses to start a plan that writes a code file (`.js`, `.ts`, `.go`, `.py` and the like) that no formatter covers, and `keel checks init` marks Prettier and `gofmt` as formatters and says which languages still have none. It also adds the code health check for the languages of the project, found from its files or, in a new project, from `package.json`, `go.mod` and the like, and writes `.keel/setup` (`npm ci`) so that `keel run` installs the dependencies in its worktree.

    keel checks add prettier --format --files "**/*.js" --fix "node_modules/.bin/prettier --write {file}" -- node_modules/.bin/prettier --check {file}

## Your own checks, for every project

    keel checks add gofmt --format --files "**/*.go" --fix "gofmt -w {file}" --fail-on-output --global -- gofmt -l {file}

`--global` works on your own `{{config}}/checks.json`. The sandbox cannot see that folder, so `keel` copies the file into the shared agent home that sandboxes read (and `keel init` copies it again). Project checks run first, then yours.

## Code health

The `complexity` check holds every function an agent changes to a fixed standard of simple, well-structured code, in any language. `keel checks init` adds it for the languages it finds:

    {"id": "complexity", "files": ["**/*.go", "**/*.c", "**/*.h"], "timeout": 60,
     "run": ["host", "complexity", "--cognitive", "15", "--cyclomatic", "10", "--lines", "60",
             "--params", "6", "--nesting", "3", "{file}"]}

- **Cognitive complexity** counts branches, and charges more for each level of nesting, so it measures how hard a function is to read. Go is measured inside `host` (gocognit); about twenty other languages, among them TypeScript, JavaScript, Python and C, by lizard. `--cyclomatic` (plain branch count, a `switch` counted once) applies only when a check gives no `--cognitive` limit.
- **Lines, parameters and nesting** come from the syntax tree for Go and from lizard for about twenty other languages.
- **Only what changed since the last commit is judged.** A new function must be within the standard. A changed function that was within it must stay within it. A changed function that was already above it must not get worse. Functions nobody touched are not looked at.
- **The standard is fixed:** it never tightens or loosens by itself. You change it by editing the numbers in the check.
- **An exception:** a comment `keel:allow-complexity <reason>` right above a function exempts it, for code that scores high but reads well, such as a table of cases. The report of `keel run` lists every exception a run added.
- `host complexity --all <file>...` lists every function above the standard, changed or not. The planning command uses it to add a refactoring step before a step that would otherwise have to make such a function worse. `host complexity --doctor` shows which tools are there.

The complexity check is the first of the [quality capabilities](quality.md), which `keel quality on` switches on; `keel checks init` also adds the second, `duplication`, which finds new copies of code. The sandbox image has lizard. `keel checks run <file>` measures on the host too: Go always, other languages when the host has lizard.

## Commands

- `keel checks list [--global]`: the checks, with their files and commands.
- `keel checks add <id> --files <globs> [--format] [--fix "<command>"] [--fail-on-output] [--timeout <s>] [--global] -- <command>`: add one. Anything left out is asked for.
- `keel checks remove <id> [--global]`.
- `keel checks edit [--global]`: edit the file in `$EDITOR`; saved only if valid.
- `keel checks run <file>`: run the checks that apply to a file now and show each result. Use it to try a check on the host before the agent meets it.
- `keel checks init [<folder>]`: the project's setup for plans and runs: checks, install command, gate goals and `.gitignore`.

Without `--global`, these work on the project of the current folder (found upward), or on `--project <folder>`.

## Teaching the checks

When you give the same review comment twice, make it a check. The sandbox instructions tell the agent to propose the `keel checks add ...` command in a copy block when it sees a repeated problem; you decide whether it goes in. For rules that need real logic, such as an ESLint rule of your own, the rule lives in the project with its tests, and the check just runs ESLint.

## Limits

- The tool must exist in the sandbox. The image has Node, Go, Python, a Java runtime and the usual command-line tools (`rg`, `jq`, `git`), not a full JDK or the Android toolchain. See [sandboxes](sandboxes.md).
- The sandbox has no package network, so a project's linter and its plugins must already be installed in the project folder, on the host. Pure JavaScript tools such as ESLint and Prettier are the safest. Packages with native parts built for the host may not load in the sandbox.
- A check sees one file. Whole-project checks, such as a full build or the test suite, belong in a later step of the workflow, not after every edit.
- Linter configuration files are ordinary project files the agent can edit. The checks file itself is not: `.keel` is mounted read-only. Protecting the linter's own config is planned (see `design/quality-checks.md`).
- Codex and Cursor are not covered yet.
