---
title: Layers
summary: The two layers of Keel, the sandbox with its hard limits and the factory where plans become code, and why safety never depends on the factory
order: 3
related: [overview, concepts, regulator, checks, orchestrator, security, broker, budget]
---

Keel has two kinds of layers around an agent. They do different jobs, and one must never be mistaken for the other.

## The two layers

**Layer 1: the sandbox. Hard limits.**

- It decides what the agent *can* do: which folders exist, which hosts the network reaches, which host tools run, how much it may spend.
- The agent cannot change these limits, and it does not need to cooperate with them.
- If everything in layer 2 failed, the damage would still be contained here.
- Parts: OpenShell isolation, read-only settings and hooks, network policy, credential placeholder, [broker](broker.md), [budget](budget.md). See [security](security.md).

**Layer 2: the factory.**

- It decides how agents *should* work inside the sandbox, so that they work smoothly, cheaply and well, and it turns plans into running code: a physical line with stations and a finished product at the end.
- It has two rooms. The **planning room** is where you talk to an agent, research and write the plan. The **production floor** is where workers build the plan, with gates between the stations and a check at the end. See [plans and runs](orchestrator.md).
- It is not a security boundary. A rule here may be wrong, or too strict, or skipped, and nothing breaks that the sandbox does not already contain.
- Parts:
  - **Regulator** (built, see [regulator](regulator.md)): checks each shell command the agent runs. It allows the safe ones without asking you, asks you about the unusual ones, and refuses the rest with a message that tells the agent what to do instead.
  - **Quality checks** (built, see [quality checks](checks.md)): deterministic scripts, such as a linter that runs after every edit and sends its errors back to the agent, so repeated mistakes stop reaching you in review.
  - **Plans and runs** (built, see [plans and runs](orchestrator.md)): you plan a change with an agent, then `keel run` executes the plan on the host with worker agents, a test gate after each group of steps and a final check agent, and leaves a branch to review. The workers cost no coordination tokens, because a program, not an agent, runs the plan.

## Picture

```mermaid
flowchart TB
  subgraph host["Your machine"]
    broker["Host broker<br/>checked Gradle, adb, nmap"]
    state["Budget state<br/>and logins"]
    subgraph sandbox["Layer 1: Sandbox, hard limits"]
      subgraph factory["Layer 2: Factory"]
        orch["Orchestrator<br/>plan, workers, gates"]
        reg["Regulator<br/>allow, ask, deny + advice"]
        lint["Quality checks<br/>lint after each edit"]
        agent["Agent"]
      end
    end
  end
  orch -->|starts and checks| agent
  agent -->|shell command| reg
  agent -->|file edit| lint
  reg -->|advice or go ahead| agent
  lint -->|errors to fix| agent
  sandbox -->|only checked commands| broker
  sandbox -.->|budget check| state
```

## Why keep them apart

- **Safety does not depend on the factory.** An agent can ignore advice, find a command no rule foresaw, or be talked into something. The sandbox holds anyway.
- **The factory can be strict without being dangerous.** Because a mistake in a rule costs at most a wasted step, rules can be many and opinionated: use the project's own test command, no `npx`, no waiting loops, no commits without asking.
- **Each layer has one owner.** You decide layer 1 per sandbox. Each project can shape its own layer 2.
- **Layer 2 makes a sandbox worth running unattended.** With layer 1 alone, you are asked about everything or nothing. With layer 2, routine commands go through, and you are asked only about what is worth your attention.

## Status

- Layer 1: built and in daily use. See [overview](overview.md).
- Layer 2: the [regulator](regulator.md) is built for Claude Code in sandboxes. [Plans and runs](orchestrator.md) are built too. The designs are `design/regulator.md`, `design/quality-checks.md` and `design/orchestrator.md` in the repository.
