---
title: Quality checks
summary: Commands that run on every file a sandboxed agent edits, and send what they find back to it
order: 16
commands: [keel checks list, keel checks add, keel checks remove, keel checks edit, keel checks run, keel checks init]
related: [layers, regulator, sandboxes, files]
---

A quality check is a command that runs on a file right after a sandboxed agent edits it. If it fails, its output goes back to the agent, which fixes the file before going on. It is part of the factory, not a protection: the sandbox contains the agent, and a check only helps it write better code (see [layers](layers.md)).

Typical checks are the tools you already run: ESLint, Prettier, `gofmt`, a banned-word search. Any command that takes a file can be a check.

## What happens

1. The agent edits a file (`Edit`, `MultiEdit` or `Write`).
2. The checks whose file patterns match run on that file, inside the sandbox, one after the other.
3. If one fails, the agent gets a message with the check's name, the command, and the output cut to 40 lines or 2 KB, and is told to fix it.
4. A passing check says nothing.
5. After 3 identical failures in a row on a file, the message changes: stop retrying, say what is stuck, and ask you. A loop between an agent and a check would only burn its budget.

A check whose tool is missing, or that takes longer than its timeout, is skipped. It never blocks the agent.

## Setting up

    keel checks init

writes `.keel/checks.json` for the project from what it finds: ESLint and Prettier in `node_modules/.bin`, a Go module. Or add checks yourself:

    keel checks add nofoo --files "src/**/*.js" --fail-on-output -- rg -n TODO {file}

- `--files`: comma-separated globs. `*.go` matches the file name anywhere; a pattern with a slash matches the whole path, and `**` stands for any number of folders.
- After `--` comes the command as an argument list. It runs without a shell, in the project folder; `{file}` is the edited file, relative to the project.
- The check fails when the command exits non-zero. With `--fail-on-output` it fails when the command prints anything instead, whatever its exit status. Use that for tools that print findings and exit 0 (`gofmt -l`) or exit 1 when they find nothing (`rg`, `grep`).
- `--timeout <seconds>`: default 20, at most 300.

In the file, a check can also have `"fix"`, a command that runs first, for tools that repair what they report (`eslint --fix`, `prettier --write`), and `"exclude"`, globs of files to skip.

## Your own checks, for every project

    keel checks add gofmt --files "**/*.go" --fail-on-output --global -- gofmt -l {file}

`--global` works on your own `{{config}}/checks.json`. The sandbox cannot see that folder, so `keel` copies the file into the shared agent home that sandboxes read (and `keel init` copies it again). Project checks run first, then yours.

## Commands

- `keel checks list [--global]`: the checks, with their files and commands.
- `keel checks add <id> --files <globs> [--fail-on-output] [--timeout <s>] [--global] -- <command>`: add one. Anything left out is asked for.
- `keel checks remove <id> [--global]`.
- `keel checks edit [--global]`: edit the file in `$EDITOR`; saved only if valid.
- `keel checks run <file>`: run the checks that apply to a file now and show each result. Use it to try a check on the host before the agent meets it.
- `keel checks init [<folder>]`: a starter file.

Without `--global`, these work on the project of the current folder (found upward), or on `--project <folder>`.

## Teaching the checks

When you give the same review comment twice, make it a check. The sandbox instructions tell the agent to propose the `keel checks add ...` command in a copy block when it sees a repeated problem; you decide whether it goes in. For rules that need real logic, such as an ESLint rule of your own, the rule lives in the project with its tests, and the check just runs ESLint.

## Limits

- The tool must exist in the sandbox. The image has Node, Go, Python and the usual command-line tools (`rg`, `jq`, `git`), not the JDK or Android toolchain. See [sandboxes](sandboxes.md).
- The sandbox has no package network, so a project's linter and its plugins must already be installed in the project folder, on the host. Pure JavaScript tools such as ESLint and Prettier are the safest. Packages with native parts built for the host may not load in the sandbox.
- A check sees one file. Whole-project checks, such as a full build or the test suite, belong in a later step of the workflow, not after every edit.
- Linter configuration files are ordinary project files the agent can edit. The checks file itself is not: `.keel` is mounted read-only. Protecting the linter's own config is planned (see `design/quality-checks.md`).
- Codex and Cursor are not covered yet.
