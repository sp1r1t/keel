---
title: Agent homes
summary: Where sandboxed Claude keeps settings and history, and why the hooks cannot be removed
order: 10
commands: [keel init]
related: [sandboxes, budget, security]
---

Your own Claude config folders (`~/.claude`, `~/.claude-7bit`, ...) are never mounted into a sandbox. They hold your settings and hooks, the transcripts of all your projects, and your full login. Sandboxes get agent homes of their own instead, in two parts.

## Shared, read-only part

`{{data}}/homes/claude/shared`, mounted read-only at `/etc/claude-code` in every sandbox:

- `managed-settings.json`: Claude Code's managed settings, which take precedence over every other settings file. They hold the budget hooks (`host --hook`). Because the mount is read-only, an agent cannot remove its own hooks. `keel init` rewrites this file.
- `CLAUDE.md`: instructions for every sandboxed agent: what the sandbox is, how to use `host`, which host commands exist, and to stop with a handoff note when the budget is used up. `keel init` writes it once; after that it is yours to edit.

## Writable part per sandbox

`{{data}}/homes/claude/<sandbox>`, mounted at the same path and set as `CLAUDE_CONFIG_DIR`:

- transcripts, session state, to-dos and Claude Code's own settings for that sandbox;
- agents of one project never see the history of another;
- `keel delete` keeps it, so a recreated sandbox continues with its history;
- it holds no login: the login is attached per session as an OpenShell provider (see [accounts](accounts.md)).

## Sessions in the agent homes

Keel treats the homes folder as one more account folder: `keel sessions` lists sandbox sessions next to host sessions, and the budget counts them.

## Codex and Cursor

They will get homes with the same split (`CODEX_HOME` for Codex) when they are supported.
