---
title: Terms
summary: Sandbox, session, account, kind, window and the three kinds of profile
order: 2
related: [overview, sandboxes, sessions, accounts]
---

Keel's pages use these words with one meaning each.

## Sandbox

One isolated environment: a container on Linux, a small VM on macOS. It has its mounts, its network policy and its broker profile.

- It exists from creation until `keel delete`. In between it is running or stopped; a stopped sandbox uses no CPU or memory.
- A **planning room** is the sandbox where you talk to an agent: research, questions, the plan. It belongs to one project folder and has a fixed name, so `keel start` always reconnects to the same one. In settings and logs it is the `main` kind.
- A **factory floor** is the sandbox where `keel run` turns a plan into code, with its workers, repair agent and check agent. Each project has one, kept between plans. It is the `worker` kind.

Together, the planning room, the factory floor and the rules and scripts that guide the agents in them are the **factory**, layer 2 of Keel (see [layers](layers.md)). The sandbox itself is layer 1.

## Session

One agent conversation, including every subagent it starts. For Claude Code, a session is one session ID: one transcript file plus a folder with its subagents' transcripts.

- Starting `claude` creates a session. `--resume` and `--continue` continue one. `/clear` starts a new one. Compaction stays in the same session.
- A sandbox runs many sessions over its life, one after the other or at once.
- The token budget is counted per session.

## Account

One login of a provider, for example your Claude Max subscription. Keel stores the login and hands it to sessions. Each session picks an account; one is the default. See [accounts](accounts.md).

## Window

The provider's usage limit, for Claude subscriptions a rolling 5-hour window. Keel measures budgets as a share of it: "25%" means a quarter of what the account may use in 5 hours.

## Kind

`main` or `worker`. The kind sets a session's budget (25% or 10% of the window) and how many subagents it may run at once (4 or 2). Sessions on the host count as `main` unless `KEEL_KIND` says otherwise.

## Three kinds of profile

The word "profile" means three different things here:

- **Broker profile**: which host tools a sandbox may use through the broker, for example `android` (Gradle, `adb`, `device`) or `recon` (`nmap`). Chosen with `keel start --profile`.
- **OpenShell provider profile**: OpenShell's description of a credential: which environment variable holds it, which header it goes in, which hosts may receive it. Keel brings its own, `keel-claude`. See [accounts](accounts.md).
- **Keel profile** (planned): everything one kind of work needs in one place: kind, mounts, policy, broker profile, budget.

## Agent home

The folder where an agent CLI keeps its settings, login state and history. Sandboxes get their own, separate from your `~/.claude*` folders. See [agent homes](agent-homes.md).

## Broker

A service on the host that runs approved commands (Gradle, `adb`, `device`, `nmap`) for sandboxes, after checking them. See [broker](broker.md).
