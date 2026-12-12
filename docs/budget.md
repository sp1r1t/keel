---
title: Token budget
summary: How sessions are limited to a share of the 5-hour window, and how to change limits
order: 8
commands: [keel budget hook, keel budget status, keel budget measure, keel sessions]
related: [sessions, accounts, security, files]
---

## What it does

Every Claude Code session may use a share of its account's usage window: by default 25% for `main` sessions (the planning room) and 10% for `worker` sessions (the factory floor). Over that, every tool call of the session is refused, with the instruction to write a short handoff note and stop.

It applies wherever the hook is installed: in every Keel sandbox, and in host sessions of each Claude config folder whose `settings.json` has the hooks (see [installing](install.md)).

## How usage is counted

- **Rolling window:** the budget counts usage in the last 5 hours. Older usage drops out, so a stopped session can continue later without a grant.
- **In API dollars:** each model reply is priced with the model's API prices: input, output, cache reads, and cache writes at 1.25 times the input price.
- **Per session:** a session's usage is its main transcript plus all its subagents' transcripts. Each reply is counted once, even though Claude Code writes it in several parts.
- **Calibration:** to turn dollars into a share of the window, each account has a calibration in dollars per 1% of its window. It was measured from weeks of usage history; for example, a Claude Max 5x account is about $0.74 per 1%, so about $74 per window.
- **Which account:** for host sessions, the Claude config folder in the transcript's path. For sandbox sessions, the session's Keel account (see [accounts](accounts.md)).

## Subagents

- A `main` session may run 4 subagents at once, a `worker` session 2.
- A new subagent is refused when that many are running, or when the session has used 90% of its limit.
- An approved `Agent` call counts as running from the moment it is approved (for up to 2 minutes, until the subagent starts), so several started in one reply count against the cap.
- A subagent whose transcript has not changed for 20 minutes no longer counts as running.

## Changing limits

- **One session, now:** `{{grant}} <session> <percent>` adds percentage points for one window. A main session at 25% with a grant of 10 may use 35% until the grant expires.
- **One session, exactly:** `{{set}} <session> <percent>` fixes its limit at that value. It replaces the kind's limit and any grants, and lasts until you revoke it, also across windows. `{{set}} <session> 0` stops a session at its next tool call.
- **Undo:** `{{revoke}} <session>` removes a session's grants and fixed limit, so its kind's limit applies again.
- **All sessions:** edit `kinds` in `{{config}}/budget.json`. The hook reads the file on every call, so changes apply at once, also to running sessions.
- **One new host session:** `KEEL_BUDGET_PCT=40 claude` sets its limit; `KEEL_KIND=worker claude` makes it a worker.
- `keel budget status <session>` shows usage, limit, grants and running subagents. It also adds up the session's tokens, subagents included, for the whole session and for the current window. Each reply is counted once, even when the transcript writes it in several parts.
  - **input** is everything the model read: cache read, cache write and uncached tokens together.
  - **uncached** is the API's `input_tokens`: only what follows the last cache breakpoint. Claude Code caches nearly everything, so this is usually a few tokens per reply.
  - **output** is what the model wrote.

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
  "kinds": {
    "main":   { "session_pct": 25, "max_agents": 4 },
    "worker": { "session_pct": 10, "max_agents": 2 }
  },
  "accounts": {
    "/home/me/.claude-7bit": { "usd_per_pct": 0.742 },
    "/home/me/.claude-work": { "usd_per_pct": 0.158 }
  },
  "prices": {
    "opus":   { "input": 4,   "output": 20,  "cache_read": 0.2 },
    "sonnet": { "input": 2,   "output": 10,  "cache_read": 0.1 },
    "haiku":  { "input": 0.1, "output": 0.5, "cache_read": 0.01 }
  }
}
```

- `accounts` is keyed by the Claude config folder's full path.
- `prices` are dollars per million tokens, matched by a part of the model name.
- An account without a calibration is counted but not limited.

## How the hook works

`keel budget hook` is a Claude Code hook: `PreToolUse` (every tool call), `SubagentStart` and `SubagentStop`.

1. Claude Code passes the event as JSON: session ID, transcript path, tool name and input.
2. Keel locks the session's state file (`{{state}}/budget/<session>.json`), so parallel calls don't overwrite each other.
3. It reads each transcript from where it stopped last time. The first check of a long session takes a fraction of a second; later checks take a few milliseconds.
4. It adds up the costs in the window, converts them to percent, and compares with the limit plus grants.
5. To refuse, it answers with Claude Code's `deny` decision and a reason the agent reads. To allow, it prints nothing.

In a sandbox, the hook is `host --hook`: it forwards the event to the [broker](broker.md), which runs the same logic on the host. The state stays out of the agent's reach.

## Measured usage

Besides its own estimate, Keel reads each account's usage as the provider reports it: the share of the 5-hour and the weekly window used, and when each resets. This is what the provider enforces, including use outside Keel such as claude.ai.

- **Claude:** every model reply carries the account's windows in its headers. Keel's login token cannot read Anthropic's usage page, so the broker sends one minimal Haiku request per account (a few dozen tokens) and reads the headers of the answer.
- **Only while sessions run:** the broker does this every 5 minutes for each account on which a session's budget hook ran in the last 10 minutes. A request starts a new 5-hour window when none is running, so an idle account is never probed.
- **Codex:** every Codex transcript reports the account's windows; the budget hook records them as it reads the transcript, without extra requests.
- `keel accounts` shows each account's latest reading and its age. When the readings cover enough growth of a window, it also shows a measured calibration: Keel-tracked dollars per 1% of the window. Use outside Keel grows the window without Keel seeing the cost, so the measured figure is lower than the true one when you use the account elsewhere.
- `keel budget measure [<account>]` reads one account now.

The readings do not change any limit yet; they are the base of the budgeteer (`design/budgeteer.md` in the repository).

## Limits of the budget

- **One reply late:** a reply's usage reaches the transcript only after its tool calls run, so the hook sees usage up to the previous reply. A session can go over its budget by one reply, and all tool calls of one reply pass or fail together.
- **No interruption:** a reply being generated cannot be stopped; the budget acts at the next tool call. A reply without tool calls is never stopped.
- **Fails open:** without a calibration for the account, or on an error, the hook allows the call and logs to stderr. A bug in the hook cannot stop your work, but the budget is not enforced while it is broken.
- **On the host, it is a seatbelt, not a lock:** the guard only reads the text of tool calls. A host session could still change the budget files through a script that builds the path. It reliably stops runaway use; it does not stop an agent set on getting around it. In a sandbox, the budget files are simply not there.
- **Per session only:** many sessions together can still use up the window. A budget across all sessions of a sandbox is an open question.
