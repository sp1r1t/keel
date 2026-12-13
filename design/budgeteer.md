# Keel budgeteer: design

Status: phase 1 built (measured usage per account: `cli/measured.go`). Phase 2a built (`cli/budget_pool.go`, `cli/registry.go`): limits in budget dollars shown in Pro percent, extensions, reserve, kind per session, control sessions, subagent limits, the registry and `keel budget sessions`. Phase 2b built (`cli/wake.go`): waking through Happier and push notifications. Not built: placement and account switching, spare-capacity hand-outs, weekly pace, the rate limit per account, the web interface. Extends the per-session token budget (`docs/budget.md`, `cli/budget.go`).

## Purpose

All for one, one for all: the budgeteer makes the agents on one subscription share it like a team. Every agent works within the account's capacity, capacity that would go unused is handed out, agents that stopped for lack of budget are woken when budget is back, and the user can always steer.

The per-session budget limits each session alone. It cannot see the account as a whole, it never resumes a refused session, and capacity left at the end of a window is lost. The budgeteer adds the account view on top of it.

## Goals

- **The user is never locked out.** Control sessions have no usage limit, and a reserve per account stays free for them.
- **No waiting on stale refusals.** A session refused for budget is woken as soon as budget is available again: window reset, another session ending, or a grant.
- **No wasted capacity.** Capacity that the running sessions will not use before the window resets is handed out to them, within the weekly pace.
- **No runaways.** Per-session caps, subagent caps and a rate limit per account stop one session from using up the account.
- **Several providers.** Anthropic, OpenAI Codex and Cursor subscriptions are accounts with their own windows and units.

## Non-goals

- A general usage dashboard. That is usage-pacer, which stays a separate service outside Keel. The budgeteer borrows its ways of reading usage, not its code.
- Switching a task to another provider. A later step may suggest it; the user decides in Happier.
- Sessions without Keel's hook. The budgeteer depends on every session reporting through the hook, which only Keel controls.

## Model

- **Budget dollars:** the one unit for all limits. A session's use is priced with API prices (as the per-session budget does today), whatever account it runs on. A session's limit is the same on every account: a worker may not use five times more because it runs on a Max account.
- **Account:** one subscription (or later one API key). Has a provider, a plan, a reserve and one or more windows.
- **Window:** a period with a limit: Claude and Codex have 5 hours and a week, Cursor a month. Each window has percent used, reset time, a capacity in budget dollars (the account's calibration, for example about $16 per 5 hours on Pro and $74 on Max 5x), and a source: `measured` (reported by the provider) or `estimated` (from transcripts and calibration).
- **Reserve:** 5% of each window on Max plans, 10% on others; set per account. Never handed to agents.
- **Pool:** per account and window, capacity minus used minus reserve, in budget dollars. The smallest pool of an account's windows limits that account. The total pool is the sum over all accounts; the budgeteer plans with the total and keeps each account's windows within their own pools.
- **Session:** one agent session running on one account. Kind `control`, `main` or `worker`; state `running`, `waiting`, `idle` or `done`.
- **Kind belongs to the session,** like the account, not to the sandbox (today the sandbox's `--kind` decides, default `main`). Agents the orchestrator starts (roles `worker`, `gate`, `check`) are `worker`; sessions the user starts are `main`; steering sessions are `control`, set in the launch profile. The kind is separate from the regulator's role.
- **Priority:** `control` is never limited, then `main`, then `worker`. Within a kind, the session that has waited longest goes first. Priority decides the order of waking and of extensions when an account's pool cannot serve every request.

## Placement

The budgeteer chooses the account a session runs on when it starts: the account of the session's provider with the largest pool after the forecast of its running sessions. Each account's windows are kept in check on their own, so a Pro account fills up sooner and gets fewer new sessions. `keel-claude` asks the broker for the account when the launch profile sets none.

### Switching account

A Keel account belongs to the session, not to the sandbox, and the transcript stays in the sandbox's agent home. So a session moves to another account of the same provider by resuming it there (`keel resume --account`). Between providers it does not move; that stays a later suggestion to the user.

Switching costs money: the prompt cache belongs to the account, so the first reply on the new account writes the whole context to the cache instead of reading it. The switch cost is the context size times the difference between the cache write and cache read prices, for example about $0.70 for 150,000 tokens of context on Opus.

When a waiting session has no room on its account, the budgeteer decides:

1. **Cache already expired** (the session has waited longer than its cache lifetime: 5 minutes for workers, which Keel starts with `FORCE_PROMPT_CACHING_5M=1` like subagents, and 1 hour for main and control sessions): the switch costs nothing extra. Switch to the account with the most room.
2. **Own account frees room before the cache expires:** wait.
3. **Otherwise:** switch, if the other account's pool covers the wake amount plus the switch cost.

Switching ends the login of other sessions still running in the same sandbox with the old account (see `docs/accounts.md`), so the budgeteer switches only when the session is the only one running there, and waits otherwise.

## Control sessions

A control session is the user's interface into the system, such as a Happier chat steering agents.

- No usage limit and no refusals for budget. Its usage counts against the account, so agents get less, never the other way.
- Warnings instead of caps: when it passes 10%, 25% and 50% of the window, the hook returns a `systemMessage` the user sees, and allows the call.
- Set explicitly, never inferred: `KEEL_KIND=control` in the Happier launch profile, or `keel budget kind <session> control`. Agents cannot set it; the guard refuses it like grants.

## Registry

Every hook call registers the session and refreshes its row; agents do nothing extra.

- **Per session:** session ID, account, provider, project folder, kind, role, Happier session ID and title, last action, usage per window, current limit, state, reason for the state.
- **Storage:** one SQLite database in Keel's state folder on the host, replacing the JSON files per session. Out of agents' reach, as the state is today.
- **Events:** refusals, wakes, hand-outs, grants and warnings, with time and amounts, for the web interface and for tuning.

## The budgeteer process

One long-running process on the host, part of the broker (systemd user unit). Once a minute, and on every session state change:

1. Reads the measured usage of each account.
2. Splits it among the sessions by their estimated usage from transcripts.
3. Computes each account's pool and the total pool.
4. Wakes waiting sessions that now have room.
5. Writes events.

The hook stays fast: it reads the session's current limit from the database and compares. Only a session at its limit asks the budgeteer for an extension.

## Limits

All limits are in budget dollars, per 5-hour window. They are starting values: the budgeteer extends them silently while the account has room (see Extensions), so they matter only when capacity is short.

- **Base limit by kind:** `main` $4, a quarter of a Pro window; `worker` $1, a quarter of a main session; `control` none. A fixed limit or grants replace or add to it, as today.
- **Subagents:** count against the session that started them, and each has its own base limit of $1, as a worker: workers are controlled subagents. Subagents of control sessions have the same limit, and a control session may run 2 at once.
- **Subagent count:** `main` 4 at once, `worker` 2, `control` 2. The 90% subagent guard stays.
- **Rate limit per account:** at most a set share in a short period, default 15% of the window in 15 minutes, across all non-control sessions. A session over it is refused with "rate limited", marked `waiting` and woken when the rate allows.

### Measured use

From the host transcripts at the time of writing; Keel sandboxes had only test runs, which are not representative.

- **Sessions:** 11% start any subagent, and subagents are 18% of all use. In its busiest 5 hours a host session uses a median of $4 to $5, 90th percentile $18 to $20.
- **Subagents:** median $1.21, 90th percentile $2.47, 94th percentile $3.23, then a jump to $5.89 at the 95th; the long runners reach $9 to $29 over several hours.

The registry records every session and subagent run with its use per window and its extensions, so the base limits and ceilings are tuned from Keel's own data once real work runs in it.

## Extensions

A session or subagent at its limit is not stopped at once. The hook asks the budgeteer for an extension, which decides on the spot:

- **Granted** when the account's pool has room after the forecast, the account is within its rate limit, and the session's limit in this window stays under a ceiling of 8 times its base limit: $32 for main sessions, which covers past the 95th percentile of host sessions, and $8 for workers and subagents, which stops the long runners. An extension is one base limit. The agent does not notice; the call is allowed.
- **Refused** otherwise: the agent writes its handoff note and stops, and the session is `waiting` until it is woken.
- Above the ceiling only the user extends, by grant or from the web interface.
- Every extension is an event, so the web interface shows which sessions keep needing more.

## Handing out spare capacity

The expected unused capacity of an account's window is its pool minus what its running sessions will use until the reset, at their recent rate. When it is positive, the budgeteer grants extensions more freely (a higher ceiling) and wakes waiting sessions, placing them on that account.

- The nearer the reset, the more is handed out: the forecast covers less time, so it is more reliable, and what is not used is lost.
- **Weekly pace:** a 5-hour hand-out never pushes the week past its pace: used so far plus an even share of the rest of the week, keeping the reserve. Spare 5-hour capacity is spare only if the week has room.
- Monthly windows (Cursor) pace by day the same way.

## Waking

A refused session writes a handoff note and stops; the budgeteer marks it `waiting`.

- A waiting session has room when three times its base limit is free, on its own account or on one it may switch to (see Switching account), so it does not wake only to stop again.
- When a waiting session has room, the budgeteer sends it a message through Happier on the host: budget available, continue from your handoff note. Happier's login stays on the host; sandboxes do not get it.
- Several waiting sessions are woken one at a time by priority, each after the previous one's usage shows in the forecast, so a fresh window is not used up at once.
- Sessions without a Happier session ID cannot be messaged; the budgeteer notifies the user instead.

## Providers

- **Anthropic (Max, Pro):** 5-hour and weekly windows, measured from Anthropic's usage endpoint with the account's login (as `openusage` does). Per-session usage stays estimated from transcripts and is scaled to the measured total.
- **OpenAI Codex:** 5-hour and weekly windows, measured from `rate_limits` in the transcripts (`cli/codex_budget.go`). Codex reports percent, not tokens priced in dollars; its calibration (budget dollars per 1%) comes from token counts and OpenAI's API prices.
- **Cursor:** monthly included usage, measured from the Cursor dashboard API. Per-session split is rough.
- **API keys (later):** dollars per month with a hard cap.

## Web interface

Later phase. LAN-only page served by the budgeteer: accounts with their windows, reserve and pool; sessions with state, usage and limit; events. Actions: grant, set, revoke, change priority, wake now, stop.

## Phases

1. **Measured usage:** each account's windows from its provider; estimates only split usage between sessions.
2. **Registry, pool and waking:** SQLite registry, limits in budget dollars, control sessions, reserve, `waiting` state, waking through Happier.
3. **Extensions and placement:** extensions in the hook, choice of account, spare capacity, weekly pace, rate limit per account.
4. **Web interface.**
5. **More providers:** Cursor, API keys, then switch suggestions.

## Phase 2a: build plan

Phase 2a brings extensions forward from phase 3: dollar limits as small as these only work with them.

1. **Unit for the user: percent of a Pro window.** Limits are kept in budget dollars; the user sees and enters them as percent of a Pro 5-hour window (`pro_usd_per_pct` in the budget config, default 0.158). The grant and set commands take Pro percent; existing grants keep their number and expire within one window.
2. **Kinds in the budget config:** `base_pro_pct` per kind (defaults: `main` 25, `worker` 6.25), `subagent_pro_pct` (6.25), `extension_ceiling` (8), `control` with no limit. A kind entry without `base_pro_pct` gets the default of its name.
3. **Kind per session:** the kind is decided in this order: `KEEL_KIND` of the session, the sandbox's `--kind`, `default_kind`. In a sandbox `KEEL_KIND` reaches the broker as the header `X-Keel-Kind`, sent by `host --hook` like `X-Keel-Account`. `keel start` and `keel-claude` pass the host's `KEEL_KIND` into the sandbox with `--env`, as they do `KEEL_ACCOUNT`; `agentEnv` in `cli/worker.go` sets `KEEL_KIND=worker` for the orchestrator's agents.
4. **Reserve per account:** `reserve_pct` in each account's entry of the budget config (default 5 when its calibration is above $0.50 per 1%, a Max plan; 10 otherwise). The account's room is 100 minus reserve minus the higher of its measured 5-hour and weekly use (latest reading younger than 15 minutes), or minus its Keel-tracked estimate when there is no such reading.
5. **The hook, for a non-control session:** no room: deny ("account reserve reached"), and the session is `waiting`. Used at or over its limit: when there is room and the limit is below the ceiling, add one base limit (an extension) and allow; otherwise deny. Limit = base + extensions + grants, or the set limit.
6. **Subagents:** entries record the subagent they came from (`agent` in the state). A `PreToolUse` call with an `agent_id` is also checked against that subagent's own limit (`subagent_pro_pct`, with its own extensions), in the same way. Its use keeps counting against the session.
7. **Control sessions:** never denied for budget; the subagent count (2 at once) and the guard on Keel's files still apply. When the session's use passes 10%, 25% and 50% of the account's window, the hook allows the call and returns a `systemMessage` saying so, once per threshold per window.
8. **Registry:** SQLite (`modernc.org/sqlite`) as `registry.db` next to the per-session budget state, WAL mode, busy timeout. Table `sessions` (id, account, kind, cwd, transcript, first_seen, last_seen, used_usd, limit_usd, extensions, state, reason), updated on every hook call; table `events` (time, session, type, usd, detail) for extensions, refusals and warnings. The transcript reading offsets stay in the per-session JSON.
9. **Commands:** `keel budget sessions` lists the registry: per session one line with account, kind, state, use and limit in Pro percent, last action. `keel budget status` shows extensions and the account's room.
10. **Docs:** `docs/budget.md` rewritten for dollar limits shown in Pro percent, extensions, reserve, control sessions and the registry.

## Open questions

- Priority set per session by the user, in the web interface.
