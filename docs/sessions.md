---
title: Sessions
summary: Listing sessions, resuming them, and what resuming after a pause costs
order: 5
commands: [keel sessions, keel resume, keel budget status]
related: [budget, sandboxes, concepts]
---

## Listing sessions

`keel sessions` lists every Claude Code session with usage in the current window, newest first, from all configured accounts: on the host and in sandboxes. `--all` adds the ones without recent usage.

`keel sessions <words>` searches all sessions, also older ones, for those whose ID, account, project folder or title contain every word, in any case: `keel sessions gboard`, `keel sessions suave translat`.

For each session it shows:

- the session ID, which `keel resume` and the budget commands take;
- the account (`~/.claude-7bit`, `~/.claude-work`, or the Keel homes for sandbox sessions);
- the project folder and the session's title (or its first prompt, if it has no title);
- the time since its last model reply;
- its usage and limit in percent of the window, and its running subagents.

The table is wide; it reads best in a terminal. `keel budget status <session>` shows one session in detail.

## Pausing and resuming

- Leaving Claude (`/exit`, Ctrl+D) ends the process, not the session: the conversation stays in the agent home.
- `keel resume <session>` continues a sandbox session in its own sandbox and folder, from any directory. If the sandbox is stopped, it is started first. Session IDs complete in the shell, with age, folder and title.
- `keel resume` alone opens Claude's session picker in the current folder's sandbox.
- `keel resume --account <name>` continues it with another account.
- Inside a sandbox, `claude --continue` and `claude --resume` work as usual.

## What resuming costs

Claude keeps a conversation's prompt in a cache for about an hour. A session resumed later has lost it: its first reply reads the whole conversation again at full price. For a long conversation that can be a large share of the window. Resuming long sessions blindly, many at once, is what used up a whole Max window in minutes once.

- `keel resume` checks this. If the session has been idle for more than an hour, it shows the cost first (tokens, API dollars, share of the window) and asks. `--yes` skips the question; without a terminal it never resumes on its own.
- For long pauses, ask the agent for a short handoff note before leaving, and start a fresh session with it. That is usually far cheaper than resuming.

## Cleaning up

Two kinds of files belong to a session:

- **Claude Code's transcript** (`<config dir>/projects/<project>/<session>.jsonl` and a folder for its subagents). Claude Code deletes these itself once they are older than `cleanupPeriodDays`, a `settings.json` setting (30 days by default).
- **Keel's budget state** (`{{state}}/budget/<session>.json`): usage, grants and read positions. `keel sessions prune` deletes the state of sessions inactive for more than 30 days (`--older-than 7d` for another age) and of sessions whose transcript is gone. It lists them and asks first; `--yes` skips the question.

Deleting the state of a session that is still running resets its usage count and grants.

## Sessions and the budget

A session's budget follows it: usage older than 5 hours drops out, so a session stopped for being over budget can continue in the next window. See [budget](budget.md).
