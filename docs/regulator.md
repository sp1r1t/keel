---
title: Regulator
summary: How Keel guides the shell commands of a sandboxed agent, and how to see why one was allowed or refused
order: 15
commands: [keel regulate list, keel regulate add, keel regulate remove, keel regulate edit, keel regulate explain, keel regulate init]
related: [layers, security, broker, budget]
---

The regulator checks each shell command a sandboxed Claude Code agent runs. It is part of the factory, not a protection: the sandbox and the broker are what contain the agent (see [layers](layers.md)). A wrong or missing rule costs at most a wasted step.

## What it does

For every Bash command, the broker reads the command line and decides:

- **allow**: the command runs without a prompt. For routine, read-only commands.
- **ask**: you are asked. For commands that change the local repository.
- **deny**: the command is refused, and the agent gets a message that says what to do instead. The agent usually fixes its next command in one step.
- **none**: no rule applies, and Claude Code's own permission prompt decides.

A line with several commands is decided as a whole: any deny denies it, then any ask asks, and it is allowed only when every command in it is allowed.

## How a command is read

The line is parsed as Bash, so the regulator sees every command in it, also those hidden in `$(...)`, backticks, `<(...)`, loops, heredoc bodies and `bash -c '...'`. Before a rule looks at a command, these are removed: leading `NAME=value` assignments, the wrappers `time`, `nohup`, `nice`, `stdbuf`, `xargs`, `env`, `timeout` and `command`, and a system path prefix (`/usr/bin/git` is `git`). A line that cannot be read, for example with an unbalanced quote, is denied with a hint to rewrite it.

## The default rules

- **Allowed:** read and inspect tools (`cat`, `ls`, `grep`, `rg`, `find` without `-exec` or `-delete`, `head`, `tail`, `wc`, `diff`, `jq`, `stat`, `sort`, `tee`, `cd`, `echo`, and similar); read-only git (`status`, `diff`, `log`, `show`, `blame`, `grep`, `ls-files`, `stash list`).
- **Asked:** git that changes the local repository or working tree (`add`, `commit`, `checkout`, `switch`, `restore`, `reset`, `revert`, `rebase`, `merge`, `cherry-pick`, `clean`, `mv`, `rm`, `stash`).
- **Denied, with advice:** git that uses the remote (`push`, `pull`, `fetch`, `clone`); `sudo`; `export NAME=value`; a variable as the command word; `sleep` over 30 seconds; an interpreter fed a script on stdin.
- **Standard:** the everyday commands of editing, building and testing, the same in every project, so no project has to list them:
  - editing and formatting files: `sed`, `perl`, `cp`, `mv`, `mkdir`, `touch`, `ln`, `rm` without `-r`, `chmod` without `-R`, `prettier`, `gofmt`, `goimports`, `black`, `isort`, `rustfmt`, `ktlint`, `shfmt`, `clang-format`, `biome`;
  - building, running and testing: `node`, `jest`, `vitest`, `mocha`, `tsc`, `eslint`, `pytest`, `mypy`, `ruff`, `cargo`, `rustc`, `deno`, `bun`, `javac`, `java`, `kotlinc`, `python` on a file (not `-c`), anything in `node_modules/.bin/`, `npx` of a dev tool (`prettier`, `eslint`, `jest`, `vitest`, `tsc`, `mocha`, `biome`, `playwright`), `npm`/`pnpm`/`yarn` `test`, `run` and `exec`, `go build`, `test`, `vet`, `run`, `fmt` and the like, `uv run`.
  Paths are not checked; the sandbox's mounts are the limit. A project or you can deny any of them.
- **No rule:** everything else, such as `make`, `curl` or `npm install`, until the project says otherwise (next section). In the planning room, which runs in bypass mode, such a command runs. An agent of a run (worker, repair agent, check agent) has nobody to ask, so it is refused, and the run report lists it (see below).

## Your rules: project and global

Commands like `make test`, `jest` or `npm run lint` are specific to a project, so a project lists them in `.keel/regulator.json`. Rules that are about you, such as "never `npx`" or "always allow `gh pr view`", go in your own file, `{{config}}/regulator.json`, which applies to every project. Both files have the same format:

    {
      "allow": ["make", "jest", "npm test", "npm run *"],
      "ask":   [{"command": "npm install", "reason": "Confirm before installing packages."}],
      "deny":  [{"command": "npx", "reason": "Install the tool and run it directly."}]
    }

- A command is matched word by word from the program on, after wrappers (`timeout 60 jest x` is `jest x`) are removed. `npm run` matches `npm run lint`; a `*` matches any one word. A word with an expansion (`$x`) matches only `*`.
- `ask` and `deny` entries need a `reason`: it is what the agent is told, so say what to do instead.
- **Order:** the project's denies and asks, then yours, then the built-in denies, then the project's allows, then yours, then the other built-ins and the standard rules. The first match decides. So a project is more specific than your own file, and neither can allow what the built-ins deny (remote git, `sudo`, and so on). You can allow what they only ask about, such as `git commit`.
- The broker reads both files on every command, so changes apply at once. A file with an error is ignored, with a note in the broker log, and the other rules apply. `keel regulate explain` shows the error.
- Commit the project file. The sandbox mounts `.keel` read-only, so the agent cannot change its own rules; it can ask you to.

## Teaching the regulator

The sandbox instructions tell the agent: follow a refusal's advice and do not try another form of the same command; and when a command it needs was refused, or you had to approve it, end the reply with the command that would allow it, alone in a copy block, with the project folder in it so you can run it from anywhere:

    keel regulate add allow "npm run *" --project /path/to/project

You copy that one line instead of editing JSON. Add `--global` to allow it in every project. Commands that only you can run, such as `git push`, also arrive in a copy block.

These instructions are part of the shared `CLAUDE.md`. Run `keel init` after installing a new `keel` to refresh it (see [agent homes](agent-homes.md)).

## Editing the rules

Without `--global`, these work on the project of the current folder (found upward), or on `--project <folder>`. With `--global` they work on your own file.

    keel regulate init

writes a starter project file, with an allow list guessed from the project's files (`Makefile`, `package.json`, `go.mod`, Gradle).

    keel regulate list

shows every rule in the order it is checked, each marked `project`, `global` or `default`. The built-in ones are listed too, and cannot be edited.

    keel regulate add allow "npm run *"

    keel regulate add deny npx --reason "Install the tool and run it directly."

    keel regulate add allow "gh pr view" --global

adds a rule. Anything you leave out is asked for. It tells you when a built-in deny would still win.

    keel regulate remove "npm run *"

removes the entries with that command (`remove deny npx` limits it to one kind).

    keel regulate edit --global

opens the file in `$VISUAL` or `$EDITOR` and saves it only if it is valid; otherwise it offers to edit again and leaves the file as it was.

## See why

    keel regulate explain 'cd app && timeout 60 jest a.test.js && git push origin main'

prints each command found, the rule that decided it, and the decision for the line. It uses your rules and the project rules found from the current folder upward (`--project <folder>` names another). It needs no sandbox, so you can test a command before the agent runs it.

## Where it runs and how to turn it off

- It runs in the broker, on the host, as part of the hook that already does the [budget](budget.md) check. The budget is checked first; an over-budget session is refused before any rule runs.
- It applies to Claude Code sessions in sandboxes. Sessions on the host, and Codex and Cursor, are not covered yet.
- Rebuild and reinstall `keel` and run `keel broker install` to start the new broker.
- To turn it off, set `"no_regulator": true` in the broker config (`keel broker init --print` shows where it lives). The file is read on every request.
- Every ask and deny is logged with the broker's other requests (`keel broker status`).

## Roles

Agents that an orchestrator starts (see `design/orchestrator.md`) run with `KEEL_ROLE` set in their sandbox, and the regulator then applies the rules of that role on top of the usual ones. The main session has no role and is unchanged.

- `worker`: no `make` goal (the gate runs those), and no git command that records: add, commit, stash, checkout, reset, branch. `git rm` and `git mv` are allowed.
- `gate`: no git command that records, `git rm` and `git mv` included.
- `check`: no `make`, and no git command that records.
- `gate` may run `make`, to see whether its repair holds.

These agents run in Claude Code's bypass mode, so the regulator decides every shell command alone, and a command no rule allows is refused with advice to use the commands it has. The run report has a section "Refused for lack of a rule" with every such command as a pattern (the program, and its subcommand: `curl`, `go get`), and one line that allows them all in the project. The allow list grows from real runs this way.

The role denies cannot be overridden by a project's allow rule. `keel regulate explain --role worker <command>` shows the decision.

A worker can also have a file boundary: `KEEL_ALLOWED_FILES` lists the files it may write, one per line or comma separated, relative to `KEEL_BOUNDARY_ROOT` (default: its working folder). Edit, MultiEdit and Write on any other file are refused with advice to report the problem instead. The boundary stops the agent's file tools only; a shell command can still write a file, so the mounts remain the hard limit.

## Observing an agent without steering it

To measure how an agent works without Keel, start it with `KEEL_OBSERVE=1 keel agent claude ...` in a folder whose sandbox does not exist yet. The sandbox keeps every boundary (mounts, network policy, budget), but Keel stops steering the agent:

- the sandbox's agent home has Keel's hooks but neither Keel's instructions (`CLAUDE.md`) nor the shared quality checks; leave out the project's `.keel/checks.json` too;
- the session runs with the role `observe`: the regulator decides every shell command as it would for a main session, writes the decision to `~/.local/share/keel/observe/<sandbox>.jsonl`, and tells the agent nothing. Claude's own permission mode then decides, so such a run usually uses `--permission-mode bypassPermissions`;
- attempts to reach the network are in the sandbox's log (`openshell logs <sandbox>`, lines with `DENIED`).

The sandbox keeps its observed agent home: run `keel start --recreate` in the folder before using it normally.

## Not done yet

Wait-loop detection, a catch-all deny for roles, Codex and Cursor. The design is in `design/regulator.md` in the repository.
