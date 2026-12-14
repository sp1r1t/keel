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

A tool in parentheses is designed but not built yet. `keel checks init` switches on complexity, duplication and dead code, and in a Kotlin project adds the Kotlin formatter.

| Capability | Runs | Go | TypeScript / JavaScript | Python | Kotlin | Other languages |
|---|---|---|---|---|---|---|
| `complexity` | after each edit, and at the gate | gocognit (in host) | lizard | lizard | lizard | lizard: C, C++, Java, Rust, Swift and about 15 more |
| `duplication` | after each edit, and at the gate | jscpd | jscpd | jscpd | jscpd | jscpd: about 150 formats |
| `deadcode` | at the gate | deadcode (in host) | knip | vulture | detekt | — |
| `mutation` | at the final gate | (gremlins) | (Stryker) | (mutmut) | (pitest) | — |

- **complexity**: see [code health](checks.md#code-health). Go is measured inside `host` with gocognit; every other language by lizard, which has the same cognitive measure.
- **duplication**: no new copy of code, even with renamed variables. `host duplication` scans the whole project with jscpd (what `.gitignore` leaves out is skipped), so a copy of a function in another file counts, and reports the copies that involve the edited file and were not there at the last commit. A copy that was already there is not the agent's, even when it edits that code. The smallest copy that counts is 50 tokens, about five lines (`--min-tokens`). A scan of keel's own code, 200 files, takes about 0.2 seconds.
- **deadcode**: no code that the change left unused, wherever it lives. Unused code is never a warning: it fails the gate, and the repair agent removes it. It runs only at the gate, once per group, because in the middle of a step a new function may not have its caller yet. The whole project is analysed, so code whose last user a change removed counts even in a file the change did not touch; only what was not already dead at the last commit counts. Code that does not build or parse is a finding too, since dead code cannot be looked for in it. `host deadcode --all` lists all dead code, old included.
  - **Go:** the analysis of `deadcode` from golang.org/x/tools, built into `host`: a function that no `main` and no test can reach is dead. About 6 seconds on keel's own code.
  - **Python:** vulture: a function, class, method, import or variable that no code in the project names, and code after a `return`. Tests count as users, and pytest's tests and fixtures are known. Anything with a decorator is left out, because a decorator is how frameworks call code (web routes, CLI commands, tasks, properties). An argument that a signature requires but the function does not use is reported; a leading underscore (`_context`) marks it as meant. Unlike Go this is not reachability: a function that only a dead function calls looks used until that one is removed.
  - **TypeScript and JavaScript:** knip: files nothing imports, exports nothing imports, unused types and enum or class members, and dependencies in `package.json` nothing uses. Entries are what knip finds itself (`main`, `bin`, scripts, test files, the configuration of tools it knows). A file that only HTML loads is not one: a project lists such files under `entry` in `knip.json`. Code shared through browser globals instead of imports is invisible to it, apart from whole files. Needs a `package.json`.
  - **Kotlin:** detekt's unused rules: private functions, classes and properties, local variables, parameters and imports. Private code can only be used in its own file, so this fits judging the change well, but a public function no one calls any more is not found. About 3 seconds.
- **Kotlin**: all three built capabilities work for Kotlin, and the sandbox image has a Java runtime for its tools. `keel checks init` adds `ktformat` as the formatter: ktfmt in the kotlinlang style (Kotlin's official conventions), about one second a file. ktfmt rewrites the whole file and has no findings it cannot fix, so a check never stops an agent on formatting. It also removes unused imports. A project whose code was not formatted this way should be formatted once, in a commit of its own, before the first run (`ktformat --fix` on every file, in the sandbox image): otherwise the first edit to each file reformats all of it.
- **mutation**: mutation testing changes the code on purpose and checks that some test fails. A change no test notices means the tests would pass whatever the code does. Only on changed lines, at the final gate, because it is slow.

## Commands

- `keel quality list [--global] [--project <folder>]`: each capability, on or off.
- `keel quality on <capability>`: adds its check for the languages the project has. Running it again replaces an edited check with keel's current one.
- `keel quality off <capability>`: removes it.
- `keel quality table`: the table above, as Markdown.
