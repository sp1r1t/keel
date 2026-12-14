---
title: Files and folders
summary: Every file Keel reads or writes, what it holds, and who may change it
order: 13
commands: [keel init, keel broker init, keel account add]
related: [regulator, install, budget, broker, accounts, agent-homes]
---

Paths are shown as they are on this machine.

## Configuration: `{{config}}`

Yours to edit. Agents' tool calls that mention this folder are refused.

- `budget.json`: window, kinds, calibration per account, model prices. Read on every hook call. `KEEL_BUDGET_CONFIG` points Keel at another file, and the rest of this folder moves with it. See [budget](budget.md).
- `broker.json`: the broker's tools, profiles and limits, written by `keel broker init`. Read on every request. `KEEL_BROKER_CONFIG` overrides it. See [broker](broker.md).
- `accounts.json`: the accounts, their provider, Claude config folder and the default. Written by `keel account`.
- `checks.json`: your own quality checks, for every project. Written by `keel checks add --global`; copied into the shared agent home for sandboxes. See [checks](checks.md).
- `regulator.json`: your own regulator rules, for every project. Written by `keel regulate add --global`. See [regulator](regulator.md).
- `tokens/<account>`: each account's login token. The folder and files are readable only by you. See [accounts](accounts.md).

## State: `{{state}}`

Written by Keel; you rarely need to look inside. Also refused to agents.

- `budget/<session>.json`: per session: how far each transcript has been read, usage in the window, kind, limit, grants and running subagents. Each has a `.lock` file beside it. Deleting a file makes Keel read the session's transcripts again from the start, and loses its grants.
- `broker/sandboxes.json`: the registered sandboxes: name, profile, kind, mounts and a hash of each token. `KEEL_BROKER_REGISTRY` overrides it.

## Data: `{{data}}`

- `homes/claude/shared/`: the shared agent home, read-only in sandboxes: `managed-settings.json` (rewritten by `keel init`), `.claude/commands/` (the planning slash commands, rewritten by `keel init`) and `CLAUDE.md` (Keel's part between marker lines is rewritten by `keel init`; your own text outside the markers is kept).
- `homes/claude/<sandbox>/`: each sandbox's own agent home: transcripts, to-dos, Claude Code's settings. Kept by `keel delete`; remove it by hand to forget a sandbox's history. See [agent homes](agent-homes.md).
- `keel-rootfs.tar` (macOS only): the sandbox image for the VM driver. `KEEL_IMAGE` names another image or file.

## In each project

- `.keel/logs/`: the full output of every broker command. Safe to delete; add `.keel/logs/` to `.gitignore`.
- `.keel/checks.json`: the project's quality checks (see [checks](checks.md)). Commit it.
- `.keel/env`: environment variables for every command Keel runs in the project's sandboxes, one `KEY=VALUE` per line; `#` starts a comment, and `KEEL_` variables are ignored. Commit it.
- `plans/<name>.md`, `<name>.plan.json`, `<name>.progress.jsonl`, `<name>.report.md`: a plan, its groups, the record of its runs and the last report (see [plans and runs](orchestrator.md)). Commit the first three.
- `<repo>-keel-runs/<branch>/`: one worktree per `keel/` branch, next to the repository, kept between the plans on that branch. `keel branch merge` and `keel branch drop` remove a branch's worktree; `keel run clean` removes all. The branches hold the work. A branch's base is kept in git's config as `branch.keel/<name>.keelbase`.
- `.keel/regulator.json`: the project's regulator rules (see [regulator](regulator.md)). Commit it. The sandbox mounts `.keel` read-only, so the agent cannot edit it; sandboxes started before this change get the protection when they are recreated.

## Your Claude config folders

`~/.claude`, `~/.claude-work`, ... are read, never written:

- `keel sessions` and the budget read the transcripts under `projects/`.
- The budget hooks for host sessions are lines you add to each folder's `settings.json` (see [installing](install.md)).
- `keel login` runs `claude setup-token` with the account's folder set; Claude Code itself may write there.

## Service and binary

- `~/.local/bin/keel`: the binary, from `make install-cli`.
- Linux: `~/.config/systemd/user/keel-broker.service`; logs with `journalctl --user -u keel-broker`.
- macOS: `~/Library/LaunchAgents/sh.keel.broker.plist`; logs in `~/Library/Logs/keel-broker.log`.

## Temporary files

- `keel-policy-*.yaml`: a sandbox's network and file policy, written to the temporary folder while the sandbox is created, then deleted. The policy itself lives on in OpenShell.
- `keel-login-*/`: the private folder for the terminal recording during `keel login`, deleted as soon as the token is read.
