# Keel budgeteer: design

Status: phase 1 built (measured usage per account: `cli/measured.go`). Phase 2a built (`cli/budget_pool.go`, `cli/registry.go`): limits in budget dollars shown in Pro percent, extensions, reserve, kind per session, control sessions, subagent limits, the registry and `keel budget sessions`. Phase 2b built (`cli/wake.go`): waking through Happier and push notifications. Not built: tasks, placement by weekly pace, moving by handoff, spare-capacity hand-outs, the web interface (phase 3a plan below). The rate limit per account is dropped (see Limits). Extends the per-session token budget (`docs/budget.md`, `cli/budget.go`).

## Purpose

All for one, one for all: the budgeteer makes the agents on one subscription share it like a team. Every agent works within the account's capacity, capacity that would go unused is handed out, agents that stopped for lack of budget are woken when budget is back, and the user can always steer.

The per-session budget limits each session alone. It cannot see the account as a whole, it never resumes a refused session, and capacity left at the end of a window is lost. The budgeteer adds the account view on top of it.

## Goals

- **The user is never locked out.** Control sessions have no usage limit, and a reserve per account stays free for them.
- **No waiting on stale refusals.** A session refused for budget is woken as soon as budget is available again: window reset, another session ending, or a grant.
- **No wasted capacity.** Capacity that the running sessions will not use before the window resets is handed out to them, within the weekly pace.
- **No runaways.** Per-session caps, the ceiling on extensions, and subagent caps stop one session from using up the account.
- **The account does not matter to a task.** A task can do the same amount of work on any account, Pro or Max. The user never has to pick or manage accounts: account pressure decides where work runs, never whether a task may do its work.
- **Every account's week is used.** Work is spread over all accounts of a provider so that each one's weekly quota fills evenly by its reset.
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

The budgeteer chooses the account a session runs on when it starts. All accounts of a provider are used side by side, Pro and Max alike, and paced evenly against their weekly window, so every account's week is filled by its reset.

- **Weekly pace:** an account's expected use now is the elapsed share of its week times (100 minus its reserve). Its slack is expected use minus measured weekly use, in percent of its own window. Comparing in the account's own percent, not in dollars, fills every account at the same relative rate, so a Max account takes about five times the work of a Pro account.
- **Eligible:** an account whose 5-hour room holds 3 base limits of the session (the wake amount). The 5-hour window is a hard limit; the week is the pace.
- **Choice:** among eligible accounts, the one with the most slack. Ties go to the account whose 5-hour window resets sooner, as its spare capacity is lost first.
- **No eligible account:** the session waits (see Waking).
- `keel-claude` asks the broker for the account when the launch profile sets none.

Pace decides only where new work goes: new sessions, wakes, and moves. A running session keeps getting extensions on its own account as long as the account's room holds them, even when the account is ahead of its pace. Moving is for an account that is really running out, not for one that is merely ahead.

### Moving a task to another account

A task moves only when its account cannot carry it on: it was refused for the account's room (reserve reached, or no room for its next extension), and the account will not have room soon. A task at its own limit does not move; more budget for it is a grant or an extension, on the same account. Moves apply to sandbox sessions only; host sessions stay on their config folder and wait.

**By handoff (the default).** The refused session has already written its handoff note, as every refused session does. The budgeteer starts a new session on the chosen account that continues from that note:

1. **When:** the session is `waiting` for room, its account's 5-hour window does not reset within 30 minutes, and another account of the same provider is eligible (see Placement). Otherwise it waits on its own account.
2. **The new session:** started through Happier on the host (`happier session create`), in the same project folder. Keel passes the environment a Keel sandbox profile sets, `HAPPIER_CLAUDE_PATH` pointing at `keel-claude`, plus `KEEL_ACCOUNT` set to the new account, `KEEL_KIND` and `KEEL_TASK`, so it does not need the old session's launch profile (Happier does not expose it). The new session gets the old title and model. Its first message is Keel's text: the task moved from account A to account B because A ran out, the handoff note (the old session's last reply), and the instruction to continue from it.
3. **The old session** gets a message in its Happier chat: where the new session is, which account it moved to, and why, for example "Moved to 7bit: julian's 5-hour window is at its reserve and resets in 3 h 10 min. Continued in the session \"<title> (moved)\", ID cmx..., https://<relay>/session/cmx...". Happier can post only user messages, which its agent answers, so the message tells the agent to reply with the move note only and call no tools. That is one short reply on the old account. Its state becomes `moved`, and any further tool call it makes is refused with the same text. You also get a push notification with the same note.
4. **The budget carries over** (see Tasks): the new session continues with the task's use and extensions so far, so moving never resets the runaway limit.

A `main` session the user chats with moves the same way, only when its account really ran out. The user finds the new session by the title and ID in the move note, or opens it in the relay's web app through the note's link.

**By resuming the transcript (the exception).** The old session resumes on the new account with its full context (`keel resume --account`). This costs money: the prompt cache belongs to the account, so the first reply on the new account writes the whole context to the cache instead of reading it, about $0.70 for 150,000 tokens of context on Opus. It is worth it only when the context cannot be handed off in a note, so it is never automatic: the user asks for it, or a later phase decides it for a session whose cache has already expired (it waited longer than its cache lifetime: 5 minutes for workers, 1 hour for main and control sessions), where the resume costs nothing extra.

Between providers a task does not move; that stays a later suggestion to the user.

Switching a sandbox's account ends the login of other sessions still running there with the old account (see `docs/accounts.md`). The new session therefore runs in its own sandbox on the same project folder when other sessions still run in the old one.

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
- **No rate limit per account.** A first version refused all non-control sessions when together they used 15% of the account's window in 15 minutes. It is dropped: it is a share of the account's own window, so the same work trips it on Pro and not on Max, which breaks the rule that the account does not matter to a task. It also refused work the account could carry (a fresh session reading its context is a burst, not a runaway) and offered the user no command to fix it. Runaways are stopped by the per-session limits: extensions come one base limit at a time, up to the ceiling, and subagents have their own limits and a cap on how many run at once. An account's pace is handled by placement, not by refusals. A burst guard per task, in Pro percent so it is the same on every account, is added only if the registry shows a runaway that these miss.

### Tasks

A task is the work a session started; it keeps its identity when it moves to another account.

- **Task ID:** the ID of the first session. A session started by a move has `KEEL_TASK` set to it, which reaches the broker as `X-Keel-Task` like `X-Keel-Account`; without it, the session starts a new task.
- **Limit per task:** use, extensions, grants and a fixed limit belong to the task. The task's use in the window is the sum over its sessions. Grant, set and revoke accept a session or a task ID.
- The registry and `keel budget sessions` show sessions grouped by task, with moves: "moved from julian to 7bit, 14:05".

### Measured use

From the host transcripts at the time of writing; Keel sandboxes had only test runs, which are not representative.

- **Sessions:** 11% start any subagent, and subagents are 18% of all use. In its busiest 5 hours a host session uses a median of $4 to $5, 90th percentile $18 to $20.
- **Subagents:** median $1.21, 90th percentile $2.47, 94th percentile $3.23, then a jump to $5.89 at the 95th; the long runners reach $9 to $29 over several hours.

The registry records every session and subagent run with its use per window and its extensions, so the base limits and ceilings are tuned from Keel's own data once real work runs in it.

## Extensions

A session or subagent at its limit is not stopped at once. The hook asks the budgeteer for an extension, which decides on the spot:

- **Granted** when the account's pool has room after the forecast and the session's limit in this window stays under a ceiling of 8 times its base limit: $32 for main sessions, which covers past the 95th percentile of host sessions, and $8 for workers and subagents, which stops the long runners. An extension is one base limit. The agent does not notice; the call is allowed.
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
3. **Extensions and placement:** extensions in the hook, tasks, choice of account by weekly pace, moving by handoff, spare capacity.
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

## Phase 3a: build plan

Placement by weekly pace and moving by handoff, for sandbox sessions.

1. **Drop the rate limit per account:** remove `accountRateUSD`, the `rate_limit_pct` and `rate_minutes` settings and the `rate` wake reason (uncommitted in the `budgeteer` worktree). Unknown keys in the budget config stay accepted, so a config that still has them works.
2. **Tasks:** `KEEL_TASK` passed by `keel start` and `keel-claude` with `--env`, sent by `host --hook` as `X-Keel-Task`. The per-session state and the registry's `sessions` table get a `task` column; limits, extensions and grants move to a `tasks` table (id, limit_usd, extensions, set_usd, grants). The hook sums the window's use over the task's sessions.
3. **Weekly pace:** from each account's latest measured weekly reading: slack and eligibility as in Placement. `keel accounts` shows each account's pace ("12% behind", "4% ahead").
4. **Placement:** the broker answers `keel-claude`'s question for an account by slack. Wakes pick the waiting session's own account when it is eligible, else the eligible account with the most slack, which turns the wake into a move.
5. **Moving:** the budgeteer process runs the move for a session that qualifies: `happier session create --path <project> --env HAPPIER_CLAUDE_PATH=<keel-claude> --env KEEL_ACCOUNT=<account> --env KEEL_KIND=<kind> --env KEEL_TASK=<task> --model <model> --title "<title> (moved)" --prompt <Keel's text with the handoff note> --json`, then posts the move note with the new session's title, ID and web link in the old session (`happier session send`), sends a push notification (`happier notify`), and marks the old one `moved`. Events `moved` (old session) and `continued` (new session) in the registry.
6. **Commands and docs:** `keel budget sessions` groups by task and shows moves; `keel budget status` takes a task ID. `docs/budget.md` loses the speed limit and gains placement, pace and moves.

## Open questions

- Priority set per session by the user, in the web interface.
- **Link to a Happier session:** none opens the Android app from a chat message (Happier 0.2.16, tested). The app's route is `/session/<id>`, but the chat's link handler opens only `http`, `https` and `mailto` links (in the browser), treats anything with a `/` as a workspace file, and ignores the rest: `happier:///session/<id>` and `happier://session/<id>` both opened as files ("File does not exist"). A session created through the `session.spawn_new` action from inside a chat does not show up in that chat either, and the app does not navigate to it. Session mentions in message metadata would render as references, but neither `happier session send` nor the `session.message.send` action can attach them. What works: the relay's public web address, `https://<relay>/session/<id>`, opens the session in the web app (not the Android app). So the move note names the new session's title and ID and carries that web link. Worth asking Happier for one of: `happier:` session links routed in messages (and as Android app links), or a metadata/mention option on `happier session send`.
- **`--env` on `session create`:** that it reaches the started agent is untested; check with a dry run before building step 5.
- **Happier's own account switching:** Happier can wait out a usage limit and resume, and switch accounts in its connected-services pools (`switch_account_now`). Make sure it stays off for Keel sandbox sessions, so the two do not act on the same session.
- **Workers:** the orchestrator's agents have no Happier session. Their moves go through the orchestrator, which restarts the step on the chosen account with the handoff note, once it asks the broker for an account per step.
