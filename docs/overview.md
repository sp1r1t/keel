---
title: Keel overview
summary: What Keel is, its parts, and where to start
order: 1
commands: [keel docs, keel start, keel sessions]
related: [layers, concepts, install, sandboxes]
---

Keel runs coding agents in sandboxes and keeps them within limits you set. Claude Code is fully supported. Codex and Cursor run in the sandbox too (`keel agent codex`, `keel agent cursor`), so far without the regulator, the quality checks and the factory's workers.

Keel is built on [OpenShell](https://github.com/ai-openshell/openshell), which provides the sandboxes and enforces their file, network and system-call rules. Keel adds what OpenShell does not have: token budgets, logins per account, access to host tools, and one command to start a project's sandbox.

## What Keel guarantees

- **No session uses up your subscription.** Every Claude Code session has a token budget: a share of the account's 5-hour usage window. Over budget, its tool calls are refused and the agent is told to stop. This applies to sessions on the host too, not only in sandboxes.
- **A sandboxed agent sees only its project.** The project folder is mounted; your home folder, SSH keys and other projects are not there.
- **A sandboxed agent reaches only what is allowed.** Network access is limited to the Claude API. Host tools such as Gradle, `adb` and `nmap` are reached only through the broker, which checks every command.
- **A sandboxed agent cannot take your login.** It sees a placeholder instead of the token; OpenShell inserts the real token only into Claude Code's requests to Anthropic.

## The parts

Keel has two layers: hard limits (the sandbox) and the factory inside it, where agents plan and build. See [layers](layers.md).

- **`keel`**: one command (Go, with one library, a shell parser) for everything below. It runs on the host.
- **Sandboxes**: one planning room per project folder, started with `keel start`. See [sandboxes](sandboxes.md).
- **Regulator**: part of the factory; it checks the shell commands of a sandboxed agent. See [regulator](regulator.md).
- **Quality checks**: commands that run on every file the agent edits and send what they find back to it. See [checks](checks.md).
- **Budget hook**: `keel budget hook`, run by Claude Code before every tool call. See [budget](budget.md).
- **Accounts**: the logins sandboxes use, chosen per session. See [accounts](accounts.md).
- **Broker**: a service on the host that runs approved host commands for sandboxes. See [broker](broker.md).
- **Agent homes**: Claude Code's settings and history for sandboxes, kept apart from your own. See [agent homes](agent-homes.md).

## Everyday use

- `keel start` in a project folder: starts (or reconnects to) its sandbox and runs Claude in it.
- `keel start --account work`: the same, logged in with another account.
- `keel sessions`: every session with usage in the window, with its budget.
- `keel resume <session>`: continue a sandbox session later.
- `{{grant}} <session> <percent>`: give a session more budget.
- `keel docs <topic>`: these pages in the terminal.

## Status

- Built and in daily use on Linux: budget hook, accounts, planning rooms, broker.
- macOS (Apple Silicon): the code supports OpenShell's VM driver and the broker is tested there, but a sandbox image for arm64 is not published yet.
- Built, newer: the factory: planning commands, `keel run` with its factory floor (see [plans and runs](orchestrator.md)).
- Built, newest: quality capabilities: complexity, duplication and dead code in Go, TypeScript and JavaScript, Python and Kotlin (see [quality capabilities](quality.md)). Mutation testing is designed, not built.
- Planned: automatic stop of idle sandboxes, Keel profiles, and the regulator, quality checks and factory workers for Codex and Cursor.
