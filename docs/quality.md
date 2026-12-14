---
title: Quality capabilities
summary: Kinds of quality measure a project switches on, each with one tool per language
order: 17
commands: [keel quality list, keel quality on, keel quality off, keel quality table]
related: [checks, orchestrator, layers]
---

A capability is one kind of quality measure: complexity, duplication, dead code, mutation testing. Each works in several languages, through one tool per language, behind one command. A project switches the capabilities it wants on; a capability that is on is a [quality check](checks.md) with the capability's id, so it runs after each edit and again at each gate like any other check, and a run does not start when its tool is missing in the sandbox.

Every capability judges only what an agent changed, never the whole project: a worker never fails on code it did not touch.

## The table

A tool in parentheses is designed but not built yet. `keel checks init` switches on complexity and duplication, and dead code in a Go project.

| Capability | Runs | Go | TypeScript / JavaScript | Python | Other languages |
|---|---|---|---|---|---|
| `complexity` | after each edit, and at the gate | gocognit (in host) | lizard | lizard | lizard: C, C++, Java, Kotlin, Rust, Swift and about 15 more |
| `duplication` | after each edit, and at the gate | jscpd | jscpd | jscpd | jscpd: about 150 formats |
| `deadcode` | at the gate | deadcode (in host) | (knip) | (vulture) | — |
| `mutation` | at the final gate | (gremlins) | (Stryker) | (mutmut) | — |

- **complexity**: see [code health](checks.md#code-health). Go is measured inside `host` with gocognit; every other language by lizard, which has the same cognitive measure.
- **duplication**: no new copy of code, even with renamed variables. `host duplication` scans the whole project with jscpd (what `.gitignore` leaves out is skipped), so a copy of a function in another file counts, and reports the copies that involve the edited file and were not there at the last commit. A copy that was already there is not the agent's, even when it edits that code. The smallest copy that counts is 50 tokens, about five lines (`--min-tokens`). A scan of keel's own code, 200 files, takes about 0.2 seconds.
- **deadcode**: no code that the change left unused, wherever it lives. Unused code is never a warning: it fails the gate, and the repair agent removes it. It runs only at the gate, once per group, because in the middle of a step a new function may not have its caller yet. For Go, `host deadcode` has the analysis of `deadcode` from golang.org/x/tools built in: a function that no `main` and no test can reach is dead, in the whole module, so a function whose last caller a change removed counts even in a file the change did not touch. Only functions that were not already dead at the last commit count. Code that does not build is a finding too, since dead code cannot be looked for in it. `host deadcode --all` lists every dead function, old ones included. A trial on keel's own code takes about 6 seconds. TypeScript and JavaScript will use knip, Python vulture.
- **mutation**: mutation testing changes the code on purpose and checks that some test fails. A change no test notices means the tests would pass whatever the code does. Only on changed lines, at the final gate, because it is slow.

## Commands

- `keel quality list [--global] [--project <folder>]`: each capability, on or off.
- `keel quality on <capability>`: adds its check for the languages the project has. Running it again replaces an edited check with keel's current one.
- `keel quality off <capability>`: removes it.
- `keel quality table`: the table above, as Markdown.
