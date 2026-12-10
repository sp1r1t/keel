# To do

Order of importance: it runs, it works, it is good, it delivers. Publishing comes after that.

## Make it solid

- Measure tokens: run a real plan with `keel run` and the same change in one long session, and compare. The 80% claim of the reference is unverified with Keel.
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
