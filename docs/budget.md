---
title: Token budget
summary: How sessions share an account's usage window: limits, extensions, the reserve, control sessions
order: 8
commands: [keel budget hook, keel budget status, keel budget sessions, keel budget measure, keel sessions]
related: [sessions, accounts, security, files]
---

## What it does

All sessions on an account share its usage window, and Keel's budget makes them share it well:

- **Every session starts with a small limit,** the same on every account: 25% of a Pro window for `main` sessions (the planning room), 6.25% for `worker` sessions (the factory floor), and 6.25% for each subagent.
- **A session at its limit gets more** while its account has room: one more starting limit at a time (an extension), up to 8 starting limits. The agent does not notice.
- **Each account keeps a reserve** for you: 5% of its windows on a Max plan, 10% on others. When the rest is used, agents are refused.
- **Control sessions are never limited:** your own sessions that steer the others. They are told when they pass 10%, 25% and 50% of the account's window.
- **When a session is refused,** every tool call is denied, with the instruction to write a short handoff note and stop.

It applies wherever the hook is installed: in every Keel sandbox, and in host sessions of each Claude config folder whose `settings.json` has the hooks (see [installing](install.md)).

## The unit: percent of a Pro window

Limits are shown and entered in percent of a Pro plan's 5-hour window, whatever account a session runs on. A Max account's window holds about five times as much, so a percentage of it would let the same agent use five times more. Keel prices usage in API dollars (below) and turns dollars into Pro percent with `pro_usd_per_pct` (default $0.158 per 1%, about $16 per window).

Use of an account's own window, for its room and reserve, is in percent of that account's window.

## How usage is counted

- **Rolling window:** a session's budget counts its usage in the last 5 hours. Older usage stops counting, so a stopped session can continue later without a grant. Extensions and grants last one window too. Keel keeps every reply's cost, model and token counts in the session's state for long-term analysis; only `keel sessions prune` deletes them.
- **In API dollars:** each model reply is priced with the model's API prices: input, output, cache reads, and cache writes at 1.25 times the input price.
- **Per session:** a session's usage is its main transcript plus all its subagents' transcripts. Each reply is counted once, even though Claude Code writes it in several parts.
- **Calibration:** to turn dollars into a share of an account's window, each account has a calibration in dollars per 1% of its window. For example, a Claude Max 5x account is about $0.74 per 1%, so about $74 per window. `keel accounts` shows a calibration measured from the account's readings next to the configured one.
- **Which account:** for host sessions, the Claude config folder in the transcript's path. For sandbox sessions, the session's Keel account (see [accounts](accounts.md)).

## Kinds

Every session has a kind, decided in this order: `KEEL_KIND` of the session, the sandbox's kind (`keel broker add --kind`), then `default_kind` in the configuration.

- **`main`:** sessions you start. 25% of a Pro window to start with, 4 subagents at once.
- **`worker`:** agents the orchestrator starts; it sets `KEEL_KIND=worker` for them. 6.25% to start with, 2 subagents at once.
- **`control`:** your steering sessions, for example a Happier chat from which you direct the others. No limit; 2 subagents at once. Set `KEEL_KIND=control` in the Happier launch profile, or start `KEEL_KIND=control claude`. `keel start` and `keel-claude` pass `KEEL_KIND` into the sandbox.

An agent cannot change its own kind: in a sandbox the kind comes from the environment Keel started it with.

## The account's room and reserve

An account's room is 100% minus its reserve minus its use: the higher of the 5-hour and the weekly window in its latest [measured reading](#measured-usage), when that reading is younger than 15 minutes, or else Keel's own estimate of its sessions.

- With no room left, every non-control session on the account is refused ("account reserve reached") and marked `waiting`.
- `keel run` checks the room of its accounts (`--account`, `--check-account`) before it makes the branch, and again before each agent. An account without room stops the run with "account reserve reached" and its numbers, without sending a step again, since its agents could only answer with nothing.
- An extension is given only when the room holds it.
- A window that has reset since the reading no longer counts.

## Subagents

- Each subagent has its own limit: 6.25% of a Pro window to start with, extended like a session's. Its usage also counts against its session. Over its limit, the subagent is told to finish with a short report.
- Subagents of control sessions have the same limit.
- A `main` session may run 4 subagents at once, a `worker` or `control` session 2.
- A new subagent is refused when that many are running, or when the session has used 90% of the most it can get (8 starting limits, or its fixed limit).
- An approved `Agent` call counts as running from the moment it is approved (for up to 2 minutes, until the subagent starts), so several started in one reply count against the cap.
- A subagent whose transcript has not changed for 20 minutes no longer counts as running.

## Seeing sessions

- `keel budget sessions` lists the sessions of the last day, grouped by folder, one short line each: kind, account, state, use and limit in Pro percent (`125% +4`: the limit after 4 extensions), and the time since the last action. It fits a phone's terminal (about 50 columns). A session is `running`, `waiting` (refused, with the reason) or `idle` (no tool call for 30 minutes).
- `keel budget status <session>` shows one session: kind, usage, the account's use, reserve and room, the limit with its base, extensions and grants, and running subagents. It also adds up the session's tokens, subagents included, for the whole session and for the current window. It finds every session the budget hook has seen, sandboxed ones included, and takes the full ID or any unique start of it, such as the 8 characters `keel budget sessions` prints; the commands below take such a start too.
  - **input** is everything the model read: cache read, cache write and uncached tokens together.
  - **uncached** is the API's `input_tokens`: only what follows the last cache breakpoint. Claude Code caches nearly everything, so this is usually a few tokens per reply.
  - **output** is what the model wrote.
- `keel sessions` shows use and limit in the same unit.

Every hook call is written to a registry (`{{state}}/budget/registry.db`, SQLite): each session's latest state, and every extension, refusal and warning as an event. It is the record for tuning the starting limits.

## Waking

A refused session writes its handoff note and stops; it is then `waiting`. Once a minute the broker looks at the waiting sessions:

- **Waiting for room** (the account's reserve was reached, or it had no room for another extension): when the account has room for 3 starting limits of the session again, the broker sends it a message through Happier: how much room the account has, what the session has used of its limit, and to continue from its handoff note. Happier continues the session, also when its agent had ended.
- **In order:** `main` sessions before `worker` sessions, then the one that has waited longest. One session per account at a time, and the next only 10 minutes later, so the first one's use shows in the account's readings before another starts. A session does not overtake the first in line.
- **Needing you** (its limit reached the ceiling of extensions, or you fixed it): you get one push notification through Happier, with the session and the reason. It is woken within a minute once you give it more (a grant, or revoking a fixed limit), or by itself once its use in the window has aged down enough for another starting limit.
- **Not run by Happier:** a session that could continue but has no Happier session gets one push notification instead; resume it yourself.
- Each wake and notification is an event in the registry, and `keel budget sessions` shows waiting sessions as "will wake" or "needs you", and when a session was woken.

How Keel knows a session's Happier session: Happier gives the agent `HAPPIER_SESSION_ID`. A host session's hook reads it from its environment. For a sandbox, `keel-claude` registers the ID for that sandbox on the host and passes it in; the broker accepts it only from that sandbox, so an agent cannot make Keel message another of your sessions. The message is always Keel's own text, sent with Happier's login on the host.

## Changing limits

- **One session, now:** `{{grant}} <session> <percent>` adds percent of a Pro window for one window.
- **One session, exactly:** `{{set}} <session> <percent>` fixes its limit at that value. It replaces the kind's limit, extensions and grants, and lasts until you revoke it, also across windows. `{{set}} <session> 0` stops a session at its next tool call.
- **Undo:** `{{revoke}} <session>` removes a session's grants and fixed limit, so its kind's limit and extensions apply again.
- **All sessions:** edit `{{config}}/budget.json`. The hook reads the file on every call, so changes apply at once, also to running sessions.
- **One new host session:** `KEEL_BUDGET_PCT=40 claude` sets its starting limit in Pro percent; `KEEL_KIND=worker claude` makes it a worker.

Agents cannot change their own budget: tool calls that mention the grant, set or revoke commands, or Keel's config or state folders, are refused. Grants and limits are yours.

## The configuration file

`{{config}}/budget.json`:

```json
{
  "window_hours": 5,
  "cache_write_factor": 1.25,
  "agent_stale_minutes": 20,
  "agent_guard_pct": 90,
  "default_kind": "main",
  "pro_usd_per_pct": 0.158,
  "subagent_pro_pct": 6.25,
  "extension_ceiling": 8,
  "kinds": {
    "main":    { "base_pro_pct": 25,   "max_agents": 4 },
    "worker":  { "base_pro_pct": 6.25, "max_agents": 2 },
    "control": { "control": true,      "max_agents": 2 }
  },
  "accounts": {
    "/home/me/.claude-7bit": { "usd_per_pct": 0.742, "reserve_pct": 5 },
    "/home/me/.claude-work": { "usd_per_pct": 0.158 }
  },
  "prices": {
    "opus":   { "input": 4,   "output": 20,  "cache_read": 0.2 },
    "sonnet": { "input": 2,   "output": 10,  "cache_read": 0.1 },
    "haiku":  { "input": 0.1, "output": 0.5, "cache_read": 0.01 }
  }
}
```

- Everything but `accounts` and `prices` may be left out; the values above are the defaults. A kind without `base_pro_pct` gets the default of its name; `main`, `worker` and `control` exist even when not listed.
- `accounts` is keyed by the Claude config folder's full path. `reserve_pct` defaults to 5 for a calibration above $0.50 per 1% (a Max plan) and 10 otherwise.
- `prices` are dollars per million tokens, matched by a part of the model name.
- An account without a calibration is counted but not limited.
- Codex sessions are limited in percent of Codex's own window, by `session_pct` of their kind (see [Codex](happier.md)).

## How the hook works

`keel budget hook` is a Claude Code hook: `PreToolUse` (every tool call), `SubagentStart` and `SubagentStop`.

1. Claude Code passes the event as JSON: session ID, transcript path, tool name and input, and the subagent's ID for a call inside a subagent.
2. Keel locks the session's state file (`{{state}}/budget/<session>.json`), so parallel calls don't overwrite each other.
3. It reads each transcript from where it stopped last time. The first check of a long session takes a fraction of a second; later checks take a few milliseconds.
4. It adds up the costs in the window, checks the account's room, extends the limit if needed and allowed, and decides.
5. To refuse, it answers with Claude Code's `deny` decision and a reason the agent reads. A control session's warning is a `systemMessage`, shown to you. To allow silently, it prints nothing.
6. It writes the session's row and the call's events to the registry.

In a sandbox, the hook is `host --hook`: it forwards the event to the [broker](broker.md), with the session's account and kind, and the broker runs the same logic on the host. The state stays out of the agent's reach.

## Measured usage

Besides its own estimate, Keel reads each account's usage as the provider reports it: the share of the 5-hour and the weekly window used, and when each resets. This is what the provider enforces, including use outside Keel such as claude.ai, and what the account's room is computed from.

- **Claude:** every model reply carries the account's windows in its headers. Keel's login token cannot read Anthropic's usage page, so the broker sends one minimal Haiku request per account (a few dozen tokens) and reads the headers of the answer.
- **Only while sessions run:** the broker does this every 5 minutes for each account on which a session's budget hook ran in the last 10 minutes. A request starts a new 5-hour window when none is running, so an idle account is never probed.
- **Codex:** every Codex transcript reports the account's windows; the budget hook records them as it reads the transcript, without extra requests.
- `keel accounts` shows each account's latest reading and its age. When the readings cover enough growth of a window, it also shows a measured calibration: Keel-tracked dollars per 1% of the window. Use outside Keel grows the window without Keel seeing the cost, so the measured figure is lower than the true one when you use the account elsewhere.
- `keel budget measure [<account>]` reads one account now.
- **Kept for analysis:** every reading is also appended to `measured/<account>.history.jsonl` in Keel's budget state, which is never shortened (`measured/<account>.json` holds the last day for quick lookups). Each reading records the Keel-tracked dollars since the account's previous good reading; the measured calibration is built from those, including the cost spent while the reported whole percent stood still.
- **The account's window is fixed:** the provider's 5-hour window starts with the first request and resets at a set time. Keel's own count for an account (the `keel accounts` column, and the room when no fresh reading exists) starts at the window's start as the latest reading gives it, not 5 hours back.

## Limits of the budget

- **One reply late:** a reply's usage reaches the transcript only after its tool calls run, so the hook sees usage up to the previous reply. A session can go over its budget by one reply, and all tool calls of one reply pass or fail together.
- **No interruption:** a reply being generated cannot be stopped; the budget acts at the next tool call. A reply without tool calls is never stopped.
- **Fails open:** without a calibration for the account, or on an error, the hook allows the call and logs to stderr. A bug in the hook cannot stop your work, but the budget is not enforced while it is broken. The registry never decides a call.
- **On the host, it is a seatbelt, not a lock:** the guard refuses what a tool call does, not the words in it: a shell command that runs the grant, set or revoke command or writes into Keel's config or state folder (a redirection, `cp`, `mv`, `rm`, `tee`, `sed -i`, an editor, `sqlite3`), and an edit of a file in those folders. Reading them, and writing text that names the commands, is allowed. A host session could still change the budget files through a script that builds the path. It reliably stops runaway use; it does not stop an agent set on getting around it. In a sandbox, the budget files are simply not there.
