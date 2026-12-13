---
title: Agent homes
summary: Where sandboxed Claude keeps settings and history, and why the hooks cannot be removed
order: 11
commands: [keel init]
related: [sandboxes, budget, orchestrator, security]
---

Your own Claude config folders (`~/.claude`, `~/.claude-7bit`, ...) are never mounted into a sandbox. They hold your settings and hooks, the transcripts of all your projects, and your full login. Sandboxes get agent homes of their own instead, in two parts.

## Shared, read-only part

`{{data}}/homes/claude/shared`, mounted read-only at `/etc/claude-code` in every sandbox:

- `managed-settings.json`: Claude Code's managed settings, which take precedence over every other settings file. They hold the budget hooks (`host --hook`), and they start every sandboxed session in bypass mode (`permissions.defaultMode: bypassPermissions`): Claude Code's own permission prompts are off, because the sandbox, the regulator and the budget are the limits, and a deny from the regulator's hook holds in bypass mode too. Claude on the host keeps its prompts; workers of `keel run` run in bypass mode too. Because the mount is read-only, an agent cannot remove its own hooks. `keel init` rewrites this file.
- `.claude/commands/`: the slash commands `/impact-analysis`, `/plan-execution` and `/simplify` (see [plans and runs](orchestrator.md)). Claude Code reads managed commands from here, so every sandboxed agent has them. Rewritten by every `keel init`; other files you put there are kept.
- `CLAUDE.md`: instructions for every sandboxed agent: the planning-agent role (the sessions you talk to in the planning room research and plan with you, and never build or run the plan), what the sandbox is, how to use `host`, which host commands exist, to stop with a handoff note when the budget is used up, and how to hand you the command that teaches the regulator a new rule. Keel's part sits between two marker lines and is rewritten by every `keel init`, so improvements reach existing sandboxes. Text you write outside the markers is kept. A file from before the markers existed is saved as `CLAUDE.md.bak` and replaced; copy your own text from it back in.

## Writable part per sandbox

`{{data}}/homes/claude/<sandbox>`, mounted at the same path and set as `CLAUDE_CONFIG_DIR`:

- transcripts, session state, to-dos and Claude Code's own settings for that sandbox;
- agents of one project never see the history of another;
- `keel delete` keeps it, so a recreated sandbox continues with its history;
- Keel fills in Claude Code's first-run answers there on every start: onboarding done, the project folder trusted, bypass mode accepted, and your own colour theme (from your Claude Code settings, else dark). A new sandbox starts at the prompt, without welcome screens. Other settings in those files are kept;
- it holds no login: the login is attached per session as an OpenShell provider (see [accounts](accounts.md)).

## Sessions in the agent homes

Keel treats the homes folder as one more account folder: `keel sessions` lists sandbox sessions next to host sessions, and the budget counts them.

## Codex and Cursor

They will get homes with the same split (`CODEX_HOME` for Codex) when they are supported.
