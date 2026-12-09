---
title: Regulator
summary: How Keel guides the shell commands of a sandboxed agent, and how to see why one was allowed or refused
order: 15
commands: [keel regulate explain]
related: [layers, security, broker, budget]
---

The regulator checks each shell command a sandboxed Claude Code agent runs. It is guidance, not protection: the sandbox and the broker are what contain the agent (see [layers](layers.md)). A wrong or missing rule costs at most a wasted step.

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
- **No rule:** everything else, such as `make`, `jest`, `npm`. Project commands are left to Claude Code's own prompt until a project rules file exists (planned).

## See why

    keel regulate explain 'cd app && timeout 60 jest a.test.js && git push origin main'

prints each command found, the rule that decided it, and the decision for the line. It needs no sandbox, so you can test a command before the agent runs it.

## Where it runs and how to turn it off

- It runs in the broker, on the host, as part of the hook that already does the [budget](budget.md) check. The budget is checked first; an over-budget session is refused before any rule runs.
- It applies to Claude Code sessions in sandboxes. Sessions on the host, and Codex and Cursor, are not covered yet.
- Rebuild and reinstall `keel` and run `keel broker install` to start the new broker.
- To turn it off, set `"no_regulator": true` in the broker config (`keel broker init --print` shows where it lives). The file is read on every request.
- Every ask and deny is logged with the broker's other requests (`keel broker status`).

## Not done yet

Project rules files, roles for worker and checker agents, wait-loop detection, Codex and Cursor. The design is in `design/regulator.md` in the repository.
