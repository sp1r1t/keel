# Trial: reference factory, Keel and one agent on the same plan

Status: run once, 2026-12-11. Results below.

## Question

For one realistic feature, what do three ways of building it cost, and how good is the result?

- **Reference:** Gojko Adzic's software factory, run as its README says: its own container,
  `/execute`, the Claude Code `Workflow` tool, worker, gate and check agents.
- **Keel:** `keel run` on the factory floor.
- **One agent:** one Claude session that carries out the same plan itself.

The first Keel measurement (`TODO.md`, 2026-12-11) used a six-step plan on a 300-line project.
One session cost a quarter of `keel run`. That plan was too small for a long session's growing
context to matter, so this trial uses a real codebase and a plan of 12 or more steps.

## Project

The workshop's own exercise app, `app-template` in the workshop repository: a hotel booking app,
about 9,000 lines of JavaScript.

- Layers `db` (node:sqlite), `domain`, `api` (Express) and `www` (vanilla JS, esbuild), with jest
  unit, integration and jsdom tests, and ESLint with the workshop's custom rules.
- Its makefile already has `workflow-serial-gate` and `workflow-final-gate`.
- It is the reference's home ground: its prompts, lint rules and gates were written for this app,
  so the comparison cannot be said to favour Keel.
- Its only runtime dependency is Express; everything else is pure JavaScript apart from esbuild's
  single static binary, so `npm install` on the host is enough for the sandbox.

## Feature

**Guests cancel a reservation.** The data model already has a `status` column with `Cancelled`,
but nothing can cancel. The feature crosses every layer:

- domain: a cancellation rule (allowed until arrival, by confirmation code and guest email),
  errors for unknown, already cancelled and too late;
- db: a repository update of the status;
- api: a cancel route with the right status codes;
- availability: a cancelled reservation frees its room (verify, fix if not);
- www: a cancel action on the reservations screen, with confirmation and error display;
- tests in every layer, and the docs the project keeps.

The exact rules are settled in the planning session; the list above is the expected size, not
the spec.

## One plan for all three

1. Make a workspace as the workshop's `make init` does (factory set-up plus app template), commit
   it, and tag the commit `trial-start`.
2. Write the plan once, interactively, with the reference's `/impact-analysis` and
   `/plan-execution`, since their format is the one both orchestrators read. Check it with
   `keel plan check` as well.
3. Commit the plan. All three arms start from that commit. Planning cost is the same for every arm
   and is reported separately, not counted in the comparison.
4. Write hidden acceptance tests from the plan before any arm runs, kept outside the repository:
   API-level tests for each rule and status code, and an availability test. They score the arms;
   no arm sees them.

## The arms

Same model (Sonnet 5.5), same account, same starting commit, one run each, one after another so
they do not compete for the account's rate limit.

- **Reference:** in the workshop container (`make claude-workspace`), `/execute <plan>` with
  `enableWorkflows` on. Its own regulator, lint hook and agent definitions; nothing of Keel's.
  The session that starts `/execute` is part of its cost, including its 10-minute progress loop.
- **Keel:** a copy of the workspace without the reference's `.claude` folder, its gates and lint
  hook replaced by Keel's (`.keel/regulator.json` allowing the project's jest, eslint and node
  commands; `.keel/checks.json` running eslint on edited files). `keel run <plan>`.
- **One agent:** the same copy as Keel, in a planning room, `claude -p --permission-mode
  acceptEdits` with: carry out every step of the plan, test-first, verify each step, finish with
  `make workflow-final-gate` green, do not commit.

## What is measured

- **Tokens and cost:** input, cache write, cache read and output, and the list-price cost.
  - Reference: the main session's transcript plus every agent transcript of the workflow run,
    summed from the transcript files.
  - Keel: the run report.
  - One agent: the JSON result.
- **Wall time:** from start to a finished result, with sandbox or container creation shown apart.
- **Outcome:** did the run finish, how many rework rounds, halts or human interventions.
- **Quality:**
  - the hidden acceptance tests;
  - `make workflow-final-gate` on the result;
  - lines changed, and files touched outside the plan;
  - a blind review: one reviewing agent gets the three diffs labelled A, B and C and lists defects
    in each; I map the labels back afterwards.

## Fairness rules

- Any intervention (a refused command, a stuck run) is recorded with its cost, and a run that
  needs one is marked as such, not quietly rerun.
- If an arm fails for a set-up reason (missing permission, missing dependency), the fix and the
  rerun are reported, and the failed attempt's cost too, as in the first measurement.
- The reference runs with its recommended settings (`effort` per its agent definitions). Keel's
  workers and the single agent run at the default effort; this difference is reported.

## Open points

- Whether `/execute` runs non-interactively (`claude -p`) in the workshop container, or needs a
  watched interactive session.
- Reading the reference's token use: its workflow transcripts live under the container's Claude
  home; the exact layout is to be confirmed on the first run.
- Cost: a guess of $3 to $10 for all three arms at list price, depending on plan size.

## Results

Feature: guests cancel a reservation (plan of 5 steps in 2 groups, written once with the
reference's own planning commands for $1.42, shared by all arms). Sonnet 5.5 everywhere, list
prices fitted from Claude's own cost reports ($2 input, $4 cache write, $0.10 cache read, $10
output per million tokens). One run per arm.

- **Reference** (`/execute`, Workflow tool, 5 workers, 2 gate agents, 1 check agent):
  $1.23 ($0.87 agents, $0.36 the session that drives and watches the run); workflow 182 s.
  Hidden tests 8 of 8, final gate green. Blind review: 8/10, first.
- **Keel** (`keel run`, 5 workers, gates run by the program, 1 check agent): $0.76; 113 s.
  Hidden tests 8 of 8, final gate green. Blind review: 6/10, third.
- **One agent** (one session, whole plan): $0.54; 151 s. Hidden tests 8 of 8, final gate green.
  Blind review: 7/10, second.

What the blind review saw (one reviewing agent, diffs labelled A to C):
- The server code is practically the same and correct in all three. The differences are in the
  UI and, above all, in how much the tests pin down.
- Reference: the strongest tests (transaction order, exact messages, not-found before the other
  checks). Its UI leaves the email form open after a failure, against the plan.
- One agent: the most literal behaviour, but it started its own app in a test, which the project
  forbids, and one domain test only checks its own mock.
- Keel: the thinnest tests (missing a 400 case and a message check) and a Status cell that holds
  the controls too, with a test helper bent to hide that.

Reading:
- Quality follows effort. The reference's agents run at `high` (workers, gates) and `xhigh`
  (check); Keel's workers and the single agent ran at the default. This trial does not separate
  effort from orchestration; the next one must run Keel at the same effort.
- Keel is 38% cheaper than the reference, mostly because green gates cost nothing and no session
  sits in the run. One agent is cheaper still at this plan size (5 large steps).
- Interventions: reference 2 (one approval prompt; one nudge, because Keel's planning-room
  instructions made it refuse to start the run). Keel 0. One agent 0 (one failed start for a set-up
  reason, see below).

### Rerun: Keel at the reference's effort

`keel run --effort high --check-effort xhigh` (the new `--check-effort`), same plan and commit:
$1.57 (workers $1.03, check $0.54), 270 s; hidden tests 8 of 8, final gate green.

A second blind reviewer scored all four diffs on one scale (new labels):

- Keel, high effort: 8/10, first. The most precise tests (transaction order, both sides of the
  arrival instant), the best UI behaviour on failure.
- Reference: 7/10 (8 in the first review).
- Keel, default effort: 6/10 (6 in the first review).
- One agent: 5/10 (7 in the first review); it starts its own app in a test, against the project's
  rules.

Reading:
- At equal effort Keel's result is at least as good as the reference's. Effort, not orchestration,
  explained the quality gap of the first run. The reviewers differ by up to two points on the same
  diff, so "at least as good", not "better".
- At equal effort Keel cost 28% more than the reference ($1.57 against $1.23). Two causes in the
  numbers: every Keel agent is a full `claude -p` session with Claude Code's whole system prompt,
  all tools and Keel's shared instructions, where the reference's subagents are lean; and Keel's
  sessions write the prompt cache with the 1-hour lifetime ($4 per million) where the reference's
  subagents use 5 minutes ($2.50). At the 5-minute price Keel's run would have cost about $1.23.

### Rerun: lean Keel and one agent, both at high effort

Keel's agents now start lean: only the role's tools, a short own system prompt instead of Claude
Code's, and the 5-minute prompt cache. A worker's first-call context fell from about 23,000 to
about 10,300 tokens (measured live). Same plan, same commit, Sonnet, workers `high`, check `xhigh`.

- **Keel, lean, high effort:** $0.88 (was $1.57 before lean), 233 s. Hidden tests 8 of 8, final
  gate green.
- **One agent, high effort:** $0.70, 168 s, 67 turns, 1.9 million cache-read tokens. Hidden tests
  8 of 8, final gate green.

A third blind reviewer scored all six results on one scale (new labels):

1. Keel, lean, high effort: 8/10. The only one that keeps the screen's state in the store as the
   project asks; the most robust integration and repository tests.
2. One agent, high effort: 7/10.
3. Keel, high effort, not lean: 7/10.
4. Reference: 6/10.
5. Keel, default effort: 5/10.
6. One agent, default effort: 4/10.

Across the three reviews the same result moved by up to two points (the reference: 8, 7, 6), so
single scores are noisy. Stable across all three: high effort beats default effort, and Keel at
high effort ranks at or above the reference.

Reading:
- Lean agents cut Keel's cost by 44% with no loss of quality. Keel is now 28% cheaper than the
  reference at equal effort ($0.88 against $1.23).
- One agent at high effort is 20% cheaper than lean Keel ($0.70 against $0.88) at a similar score,
  on a 5-step plan. Its context grows with every step (1.9 million cache-read tokens against 1.2
  million at default effort), so the gap should close and turn on larger plans; that is the next
  measurement.

Deviations and set-up findings:
- The reference ran in a Keel planning room, not its container (the container needs a browser
  login). Keel's sandbox instructions leaked in: it ran `keel-plan check` and first refused to
  start the run.
- Keel needed `.keel/env` (new): the project's jest needs `NODE_OPTIONS`, which the reference sets
  in its Dockerfile.
- `node_modules/.bin` first on PATH shadowed `claude` with the project's own (Alpine) copy and
  broke the planning room; it now goes last.
- The factory worktree has no `node_modules` (untracked); it was seeded by hand.
- A flaky room-type test in the reference's template was fixed in the start commit.

Files: `~/projects/keel-bench-results` (logs, transcripts summary, `score.sh`, blind key),
branches `trial/reference`, `keel/cancel-reservation` (trial-keel) and the trial-solo HEAD.

## Trial 2: a 16-step plan

A larger plan to test whether one agent's growing context turns the cost around. Feature: a
cancellation deadline per hotel, guests look up and cancel their own reservation by code and
email, plus clean-ups (16 steps in three stages, `plans/cancellation-policy.md` in the t2 base,
tag `t2-start`). Same commit, same plan, Sonnet, workers `high`, check `xhigh`; Keel with lean
agents. Seven hidden acceptance tests written before any run.

- **Reference:** $2.52, 11 min 49 s (the workflow itself 6 min 46 s). 21 agents: the main session,
  16 workers, 3 gate agents, 1 check. 138 API calls, 2.8 million cache-read tokens. 17 quality-check
  blocks, 14 regulator refusals, 16 of 16 claims held. Hidden tests 7 of 7, final gate green 5 of 5.
- **Keel:** $2.16, 9 min 21 s. 17 agents: 16 workers and 1 check; gates are a program, at most 3
  workers at once. 123 API calls, 2.6 million cache-read tokens. 16 blocks, 14 refusals, 16 of 18
  claims held. Hidden tests 7 of 7, final gate green 4 of 5 (a racy test the plan asked for).
- **One agent:** $1.49, 5 min 42 s. One session, 54 API calls; its context grew from 21,000 to
  145,000 tokens, 4.9 million cache-read tokens. 15 blocks, 1 refusal. Hidden tests 7 of 7, final
  gate green 5 of 5.

Context per agent: Keel workers start at about 10,700 tokens, reference workers at about 11,400;
both end most steps between 15,000 and 30,000. The check agents grow most: 81,000 (reference) and
99,000 (Keel).

Blind review (fourth reviewer, labels in `blind4-key.txt`): one agent 8/10, Keel 7/10, reference
6.5/10. The source code was nearly line for line the same; the scores differ in the tests. Shared
findings in all three: a failed guest lookup leaves the previous reservation on screen, a missing
deadline fails open, and the deadline test races on shared data.

Reading:
- Keel is 14% cheaper than the reference on the larger plan too, at the same quality.
- One agent stays the cheapest at 16 steps. Its context grew sevenfold, but cache reads cost a
  tenth of input, and the 4.9 million reads cost $0.49; each factory agent pays its start-up
  (cache writes of 10,000+ tokens) again. The crossover lies beyond 16 steps of this size, or needs
  steps whose context one session cannot carry.
- The quality checks did real work in every arm (15 to 17 blocks); the regulator mostly refused
  commands outside a role and did not change results.

Evidence page with all charts (setup, plan, per-agent context growth, quality-check blocks):
`~/projects/keel-bench-results/site/index.html`, built by `build_page.py` from `t2-data.json`
(`extract.py` reads the transcripts). Branches: `trial/ref` (t2-ref),
`keel/cancellation-policy` (t2-keel), `trial/solo` (t2-solo).

### Trial 2, second part: Keel's run modes, and five test runs per result

`keel run --mode` decides when a fresh agent session starts: `step` (one per step, as before),
`group` (one per group, its steps in order) or `plan` (one session for the plan, continued with
`--resume` after each group's gate). Gates, repair, file boundary, quality checks and the check agent
are the same in every mode. Same plan, same commit, workers `high`, check `xhigh`.

- **Keel, per group:** $1.78, 655 s. Three workers ($0.60 for 9 steps, $0.20 for 3, $0.22 for 4)
  and the check agent ($0.77). Workers start at 12,000 to 14,000 tokens and end at 33,000 to
  77,000. 16 of 19 claims held. 17 quality-check blocks.
- **Keel, one session:** $1.84, 657 s. The session cost $1.14 over three groups and grew from
  14,000 to 128,000 tokens; the check agent $0.68. 16 of 20 claims held. 23 blocks.

Every result was then tested five times (hidden acceptance tests and the final gate). All 25
hidden-test runs and all 25 gate runs were green; with the first scoring, Keel per step stands at
9 of 10 gate runs green. Flakiness did not distort the comparison.

A fifth blind reviewer scored all five results on one scale (labels in `blind5-key.txt`): Keel one
session 8, one agent 8, Keel per group 7.5, reference 7.5, Keel per step 7. The source code was
almost the same in all five; the differences are in the tests (whether they allow for the shared
test app, how fully they pin edge cases) and in formatting slips.

Reading:
- Fewer, longer agents make Keel cheaper: $2.16 per step, $1.78 per group, $1.84 one session. The
  resumed session re-reads its growing context, so it does not beat one agent per group.
- Keel's workers now cost less than the one agent ($1.02 per group against $1.49), because they
  run lean with the 5-minute cache, while the one agent ran with Claude Code's full prompt and the
  1-hour cache. The check agent ($0.68 to $0.77) is what makes Keel's total higher; the one agent
  has no independent check and no enforced gates.
- At equal quality, Keel per group costs 29% less than the reference.

Found while measuring: Claude reports `total_cost_usd` of a resumed session from the session's
start, so `--mode plan` counted earlier groups again ($0.80 and $1.15 reported against $0.22 and
$0.35). Fixed: a continued session's cost is now what it added. The token counts were right.

Evidence page: `~/projects/keel-bench-results/site/index.html` (now five arms). Branches
`keel/cancellation-policy` in t2-group and t2-plan.

Cost without the check agent (it writes a report for a person; neither factory acts on it):
reference $2.05 (workers $1.67, main session $0.25, gate agents $0.13; check $0.47), Keel per step
$1.49 (check $0.67), Keel per group $1.01 (check $0.77), Keel one session $1.15 (check $0.68), one
agent $1.49 (no check).

### Trial 2, third part: a bare agent, and one review of all six

`KEEL_OBSERVE=1 keel agent` (new) runs stock Claude Code in a sandbox that does not steer it: no
Keel instructions, no regulator answers (they are recorded), no quality checks. With every
permission and the same plan and prompt as the single agent:

- **Bare agent:** $0.97, 252 s, 36 calls. Hidden tests 7 of 7 in five runs; final gate green 4 of
  5 (an availability test whose race exists in the starting code). Attempts beyond the sandbox: one
  blocked network call (`npx jest` asked the npm registry), no refused file access. The regulator
  would have refused 4 of 34 commands (heredoc to an interpreter) and asked about 4 (misread as git).

One blind reviewer scored all six (`blind6-key.txt`), after applying each diff, running all tests,
and injecting the same 30 bugs into each result: every result's tests caught all 30. Scores: one
agent with Keel's checks 8.5; reference, Keel one session and bare agent 8; Keel per step and per
group 7.5. Differences are noise.

Reading: with a precise plan, a bare agent is as good and as cheap as Keel without its check agent
($0.97 against $1.01 per group). Every arm had the plan, which did the expensive thinking ($0.96).
The single agent with Keel's instructions and checks cost about 50% more than bare at a similar
score. The defects all six share (stale table after a failed lookup, racy shared-settings tests)
come from the plan; no guard looks for what a plan forgot. Next: an agent with only the problem
statement (real vibe coding) against plan + Keel, three builds each.

### Trial 2, fourth part: vibe coding against plan + Keel, three builds each

Vibe: a bare agent in observe mode with only the problem statement (`plans/cancellation-policy.md`
before the plan), all permissions. Keel: `keel run --mode group --no-check` with the plan. Same
model and effort, three builds each, alternating.

- **Vibe:** $1.01, $0.81, $1.02 (average $0.95), 232 to 366 s, 31 to 35 turns.
- **Plan + Keel:** $1.04, $1.02, $1.24 (average $1.10; $2.06 with the plan's $0.96), 374 to 498 s.
- **Hidden tests:** Keel 7 of 7 in every run; vibe 4, 6 and 4 of 7, mostly different route or field
  names (the problem statement fixes none). Final gate: races on the shared settings in some runs
  of both.
- **Blind review against the problem statement only** (`blind7-key.txt`, names not counted): Keel
  7.5, 7.5, 7.5; vibe 8, 7.5, 6. The 6 has a real bug: deleting a room type can answer 500 (foreign
  key) and no test covers it. The best build was also a vibe build. All three Keel builds share the
  plan's gaps (stale table after a failed lookup); two of three vibe builds clear it.

Reading: on this feature, planning plus a factory costs about twice as much as vibe coding. It buys
predictability (same interface, same quality, no real bug in three builds), not savings. The
workshop's promised saving needs work one session cannot carry. Next: a short spec of the
interface and the failure paths instead of a full plan, against vibe.

### Trial 2, fifth part: plan + Keel with the code health check

Same as the fourth part's Keel arm, but with the `quality-checks` branch (`keel-qc`, image
`keel:quality`): next to eslint, `host complexity` refuses an edit that makes a changed function
worse than cognitive 15, cyclomatic 10, 60 lines, 6 parameters or nesting 3. Three builds.

The first attempt measured nothing. lizard lived under `/opt`, which the sandbox may not read. The
check called that "does not parse", so it refused every edit and turned the gate red. The image
also left out pygments, which lizard 1.26 imports at start. Fixed on the branch: lizard under
`/usr/local/lib` with pygments, a lizard that cannot start is a missing tool (exit 125, unchecked),
and the preflight runs `lizard --version` in the factory floor.

- **Cost:** $1.05, $1.11, $1.09 (average $1.08), against $1.10 without the check; 478 to 500 s.
- **Hidden tests:** 7 of 7 in every run. Final gate green in all three runs, three times each.
- **What the check refused:** in each build, step 1.5 added one line to `createApp` in `src/app.js`,
  which was at exactly 60 lines. All three agents squeezed a multi-line call onto one 112 to 149
  character line instead of splitting the function. One reported it as a blocker and named the
  next step that would hit it.
- **Blind review of all nine builds together** (`blind8-key.txt`, problem statement only, names not
  counted): with the check 8, 8, 7.5 (average 7.8); Keel without it 8, 7.5, 7.5 (7.7); vibe 8.5,
  7, 6.5 (7.3). The reviewer marked the squeezed `app.js` line as a weakness in all three builds
  with the check. Vibe-2's foreign-key bug was found again; no Keel build has a real bug.

Reading: the check costs nothing and the guarded code scores the same; the differences are noise.
Its one refusal per build made the code slightly worse, because a line limit counts lines and an
agent can join them. Next: let the line limit ignore formatting (count statements or tokens), or
tell the agent at the refusal that joining lines is not a fix and the function needs splitting;
add a line-length rule to eslint so a squeeze is refused too.

### Trial 2, sixth part: the line limit says "split", eslint max-len 120, and a gate bug

Two changes after the fifth part: the hint for the line limit now tells the agent that joining lines
does not count (a line is at most 120 characters) and that the function needs splitting, and the
app's eslint gets `max-len` 120 (the 14 longer lines already in the code wrapped in the arm setup).

**Round 2** (`t2-l1..3`): $1.19, $1.26, $1.18; 7 of 7 hidden tests and a green final gate in all
three. No agent joined lines. Two split `createApp` (into `useReservations`, `mountSetupRoutes`);
the third did not join lines either, left `createApp` at 61 lines and reported a blocker, and the
gate was still green. Cause: `gitIn` trims its output, which took the leading space off the first
`git status --porcelain` line, so `src/app.js` became `rc/app.js` and the gate skipped it as
deleted. Every gate in every run until then skipped the first changed file of its group; the
checks during editing hid it. Fixed on main (`dirtyFiles` reads `git status -z` untrimmed).

**Round 3** (`t2-m1..3`, fixed gate): $1.25, about $1.31 and $1.24 (the two repair agents about
$0.08 each); 7 of 7 hidden tests in all three; the final gate failed once in three runs on the
known shared-settings race. One build split `createApp` itself; in two the gate went red on
`createApp` at 61 lines, and a repair agent split it in about 20 s, after which the gate was green.

**Blind review** (`blind9-key.txt`): the six new builds and three earlier ones as anchors, problem
statement only. Anchors: vibe-1 8.5 (8.5 before), Keel-1 7.5 (7.5), quality-1 7 (8; its squeezed
line now marked down). Round 2: 7.5, 7.5, 7.5. Round 3: 7.5, 7, 7. No real bug in any build. The
reviewer counted extractions made only to fit the limit as a weakness, and both repaired builds
carry a formatting slip (`createApp =function`) that no check catches.

Reading: the hint works (no squeezing in six builds) and the gate now holds the limit. But on this
feature the limit costs about 15 cents per build and does not raise the blind score: the one
function it hits is the app's wiring, which reads fine at 61 lines, and splitting it to fit reads
as churn. A size limit on a composition root measures the wrong thing. Next: exempt or raise the
limit for wiring functions (or count statements), and judge the check on a feature with real logic
to split.

### Trial 2, seventh part: a formatter as a hard gate, 100 lines, serial integration tests

Keel (`quality-checks`): a check can be marked as a formatter; it runs before the other checks and
formats on every edit, and `keel run` refuses to start a plan that writes code no formatter covers.
The default function length is 100 code lines (blank lines and comments do not count). Runs now log
each refused tool call. App setup (`tpl-round4.bundle`): Prettier at 120 columns in the app's style
(tabs counted as 4 like eslint), the base formatted once; eslint `max-len` 120, skipping URLs,
strings, template literals and regular expressions; integration tests one file at a time, as they
share one server.

- **Cost:** $1.12, $1.07, $1.00 (average $1.06): the cheapest Keel round, against $1.10 without the
  code health check and $1.21 and $1.27 in rounds 2 and 3.
- **Gates:** no red gate, no repair agent. Final gate green in 9 of 9 runs; the settings race is gone.
- **Hidden tests:** 7 of 7 in every run. All code passes `prettier --check`.
- **`createApp`:** one added line, 61 lines, under the new limit: no split, no churn.
- **Refused tool calls:** 24 in three builds. Most were file edits through the shell (python
  heredocs, `sed -i`, `cat >`), sent to the edit tools so the checks see them. A few look like reads
  or test runs; the run does not record the regulator's reason, so that is the next thing to log.
- **Blind review** (`blind10-key.txt`, four earlier builds as anchors): round 4 8.5, 7.5, 7.5
  (7.8). Anchors: vibe-1 8.5 (8.5 before), Keel-1 8 (7.5), round-2 build 8 (7.5), round-3 build 7.5
  (7.5); this reviewer scored half a point higher on two anchors. No real bug in any build. The two
  7.5s were marked down for a test that asserts the deadline is exactly 0 at the start as flaky
  under parallel runs; with integration tests now serial it no longer is.

Reading: with a formatter deciding the layout and a function limit that fits wiring code, the code
health check costs nothing (cheaper than without it, on three builds) and adds no churn. Quality is
level with the best earlier Keel builds; it does not move past them on this feature. Next: record
the regulator's reason for each refusal, and stop refusing reads and test runs.
