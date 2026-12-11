# To do

Order of importance: it runs, it works, it is good, it delivers. Publishing comes after that.

## Make it solid

- Trial 1 (design/trial.md): reference $1.23 best quality, Keel $0.76 worst, one agent $0.54. Rerun at equal effort: Keel 8/10 for $1.57, reference 7/10 for $1.23. Lean agents built: Keel high $0.88 (8/10), one agent high $0.70 (7/10), reference $1.23 (6/10). Trial 2, 16 steps: reference $2.52 (6.5/10), Keel $2.16 (7/10), one agent $1.49 (8/10); one agent still cheapest. Run modes (step, group, plan) built and measured: per group $1.78 (7.5/10), one session $1.84 (8/10), per step $2.16 (7/10); every result green in five test runs. Next: decide the default mode (group is cheapest), measure a check agent at lower effort, and find where a factory pays off (larger plans, steps one session cannot hold), and Keel's parallelism against the reference's whole-stage start.
- Factory worktree has no untracked dependencies (node_modules): seed or link them in keel run.
- Start claude by absolute path in sandboxes, so a project's node_modules/.bin cannot shadow it.
- Keel's planning-room instructions leak into other tools' sessions (the reference refused to start its own run).
- Measure tokens: first result (2026-12-11, 6-step plan, Sonnet, ~600 lines changed): `keel run` cost $0.80, one session $0.21; both passed all hidden acceptance tests. Each worker pays ~18k tokens of fixed start-up context. Next: cut the per-worker overhead (tool list, worker-only instructions), then measure a plan of 15+ steps, where one session's growing context should start to cost more.
- Test live: `--max-usd`, Ctrl-C, a halted run and its restart, `keel run clean`, and `/impact-analysis` with real `AskUserQuestion` rounds.
- A leading gate on a restart after a halt (prove the tree the stopped run left behind before sending steps).
- A timeout stops the `openshell` client; check that the agent process inside the sandbox stops too.
- Gates run in the factory floor, which has no package network: decide how a project's dependencies get in (install on the host, a registry mirror through the broker, or allowed registries).
- Sibling steps in one stage can see each other's half-written files: consider a rule or a hint in the plan commands, or per-step worktrees.
- Regulator: wait-loop detection; a catch-all deny for roles; protect-list file rules for linter config.
- Quality checks: run logging, host tools through the broker, Codex and Cursor.
- Codex and Cursor workers; a role or model per step.

## Before publishing (later)

- License, `CONTRIBUTING.md`, a code of conduct, a security policy.
- Scan for personal details: `/home/<user>` paths, LAN addresses, account names, in docs, design notes and tests.
- Refine the logo (`assets/logo.png` is a placeholder) and the docs site look.
- How company changes flow back: a fork with company settings kept outside the repository, pull requests upstream.
- CI: build, vet and test on every push; release binaries.
- Push the commits (nothing has been pushed yet).
