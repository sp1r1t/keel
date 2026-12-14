# Quality capabilities: design

Status: designed 2026-12-14. Built: step 1 (the table, `keel quality`, cognitive complexity from lizard) and step 2 (duplication). Not built: steps 3 to 7. Nothing has run in a real `keel run` yet.

## Purpose

A **capability** is one kind of quality measure that keel can switch on for a project: complexity, duplication, dead code, mutation testing, and later security and architecture rules. Each capability works in several languages, each through its own tool. Keel keeps one table, languages by capabilities, in its code; a project switches capabilities on or off; the documentation's table is generated from the same code, so it cannot drift from what keel does.

Capabilities are quality checks (see `quality-checks.md`), with the same rules: deterministic, no agent, a check that cannot run never passes, the tool check before a run covers every capability that is on.

## Languages

Go, TypeScript, JavaScript and Python first. Others (C, Kotlin, Rust, …) where a tool covers them for free, as lizard does for complexity.

## The table

| Capability | Runs | Go | TypeScript / JavaScript | Python | Rule |
|---|---|---|---|---|---|
| `complexity` | after each edit, and at the gate | gocognit (in `host`) | lizard `-Ecognitive` | lizard `-Ecognitive` | Fixed standard; changed functions only (see `quality-checks.md`) |
| `duplication` | after each edit, and at the gate | jscpd | jscpd | jscpd | No new copy of 50 tokens or more that involves changed lines; renamed variables count as copies |
| `deadcode` | gate | `deadcode` (golang.org/x/tools) | knip (project's `node_modules`) | vulture | No code that became unused in this run, wherever it lives |
| `mutation` | final gate | gremlins | Stryker (project's `node_modules`) | mutmut | No surviving mutant in lines the run changed |
| `security` (later) | after each edit | gosec | eslint-plugin-security | bandit | Pattern rules; gitleaks for secrets in every language |
| `architecture` (later) | gate | (compiler forbids cycles) | dependency-cruiser | import-linter | Generic rules only: no cycles, no orphans, no test code in production, no new dependency without approval |

## How a capability is built

The same shape as the complexity check, which becomes the first capability:

- **One `host` command per capability** (`host complexity`, `host duplication`, `host deadcode`, `host mutation`), run inside the checks runner (`checks.Internal`), so it works the same in the sandbox and in `keel checks run` on the host.
- **One adapter per language and tool.** An adapter only measures and reports, in one shape per capability (functions with metrics; clones with locations; unused symbols; surviving mutants). The rules live once, in the capability's core.
- **Only what changed counts.** Every capability judges the change, never the whole project, so a worker never fails on code it did not touch. Complexity and duplication compare with `HEAD`; dead code compares the whole module's unused functions with those at `HEAD` (the previous group's commit at a gate), so code that a change made unused counts even in a file the change did not touch.
- **A missing tool is unchecked**, exit 125, as for every check. `host <capability> --doctor` lists the adapters and what is missing.

The table in keel's code is the registry of these adapters: capability, language, tool, where it runs. `keel quality table` prints it as Markdown, and a test fails when `docs/quality.md` does not contain the same table.

## Switching

A capability that is on is an ordinary entry in `.keel/checks.json` (or the user's global checks file), with the capability's id as its id:

    keel quality list            # each capability: on or off, its languages here, tools missing in the sandbox
    keel quality on mutation     # adds the check, with the files of the languages the project has
    keel quality off duplication # removes it

`keel quality on` writes the same entry that `keel checks init` writes, so a project can still change the limits by editing the check. Running it again refreshes the entry to keel's current one.

Checks that run on the whole change rather than on one file get a new field, `"when": "edit" | "gate" | "final"` (default `edit`), and `{files}` in their command for the files the group or the run changed. The hook runs only `edit` checks; the gate runs `edit` and `gate` checks; the final gate runs all three.

## Duplication

- **Tool: jscpd 5**, a single native program (MIT, 47 MB, no Node at run time). It finds a 17-line copy with renamed variables in another file (`--ignore-identifiers`) and scans keel's Go code in 44 ms, so it can run after each edit.
- **Not lizard's `-Eduplicate`:** it missed an exact copy of a 34-line function in another file and a copy with renamed variables in the same file.
- **Not dupl:** Go only.
- After an edit, `host duplication` runs jscpd over the project and keeps the new clones that involve the edited file. The hint: extract the shared code into one function and call it from both places.
- **New is decided by jscpd itself:** `--baseline-from-ref HEAD` scans HEAD's tree with the same settings and marks each clone new or not, without writing a baseline file into the project. Without a commit, every clone is new.
- The first trial on keel found one new copy: the git test helper, copied from the complexity tests into the duplication tests. It is now one package, `gittest`.
- The 47 MB was approved on 2026-12-14.

## Dead code

The user's rule: unused code goes immediately. So dead code is never a warning: it fails the gate, and the repair agent removes it.

- **Go:** the analysis of `deadcode` from golang.org/x/tools, linked into `host` (+3.1 MB, 12.1 → 15.1 MB) instead of installing the 18 MB binary. It is short: load the module with its tests, build SSA, run rapid type analysis from every `main` and `init`, and every function declared in the module that is not reached is dead. Tests count as callers (`Tests: true`), so a helper only a test uses is alive; generated files are left out.
- **What counts:** dead now and not dead at `HEAD`, compared by package and name. `HEAD` is exported with `git archive` (package `headcopy`, shared with duplication), because `.git` is read-only in the sandbox. At a gate `HEAD` is the previous group's commit, so this is "dead code this group made".
- **It runs once per gate**, through `"when": "gate"`: a check with it is left out after each edit and run once at the gate with `{files}`, all the group's changed files it applies to (deleted files included, since deleting a file can leave its callees dead). `host deadcode` only uses the files to see whether any Go code changed; the analysis is always the whole module.
- **Code that does not build** is a finding (exit 1), not unchecked: the agent can fix it. No `go` or no `go.mod` is unchecked (125).
- The first trial on keel found two dead functions, `deleteWorkerProvider` and `lastOfKind`, both left behind by earlier changes. They are removed.
- **TS/JS:** knip 6.56 in the image (27 MB on disk, 33 MB with its folder; approved 2026-12-15), pinned with its dependencies by `image/knip/package-lock.json`. Its JSON report; the kinds that are dead code count (files, exports, types, enum and class members, dependencies), the others (unlisted, unresolved, binaries) are left to other checks. The copy of `HEAD` gets a link to the project's `node_modules`, so both sides resolve imports alike. A syntax error does not stop knip; ESLint and the tests catch it.
- **Python:** vulture 2.16 in the image (0.4 MB), behind the same `host deadcode`, which picks the analyser by the extensions of the changed files (`deadcode/lang.go`, one entry per language). No confidence threshold: vulture gives unused functions only 60%, so the 80% planned at first would have left out everything but imports. Instead `--ignore-decorators "@*"` leaves out decorated code, which frameworks call by name (routes, CLI commands, fixtures, properties). New is decided as in Go: findings now that are not at `HEAD`, by file and message. The files come from `git ls-files`, so `.venv` and other ignored folders are never read. A file that does not parse is a finding; vulture names it on stderr with exit 1, or 3 when it also found dead code.
- Dead code that was there before the run is listed in the run report and found by `keel quality scan`, for the planning room. It does not fail a worker.

## Kotlin

Added 2026-12-14 for the Android projects. Kotlin is a column of the table like Go, TS/JS and Python.

- **Complexity and duplication:** lizard has the cognitive measure for Kotlin, and jscpd reads it. Tried on a Gradle project: a function nested 5 deep and a copy with renamed names are both caught.
- **A Java runtime in the image** (Debian's `openjdk-21-jre-headless`, 194 MB; approved 2026-12-15). Before, toolchains of hundreds of MB stayed on the host. Running the Kotlin tools through the broker was the alternative, but a Gradle start per edit takes seconds and every Kotlin file needs a formatter after each edit. The Android SDK and Gradle stay on the host.
- **detekt 1.23.8** (67 MB, from Maven Central, pinned by checksum; the GitHub copy of the same release has a different checksum, so Central is the source):
  - **The formatter was first detekt's formatting plugin** (ktlint's rules, 1 MB). Measured on the user's Android project (1,301 files): 918 files failed it with 47,000 findings, and after `--auto-correct` findings remained that it cannot fix (line length, some wrapping), so an edit to such a file would be blocked until the agent rewrapped lines by hand. The project's code is closest to ktfmt.
- **ktfmt 0.65.1** (68 MB, approved 2026-12-15) is the formatter, `ktformat`: the kotlinlang style, `--dry-run --set-exit-if-changed` for the check, the plain run for the fix. ktfmt rewrites the whole file, so there is nothing it cannot fix. A project is formatted once, in its own commit, before its first run.
  - **Dead code:** detekt's five unused rules (`UnusedPrivateMember`, `UnusedPrivateClass`, `UnusedPrivateProperty` (also local variables), `UnusedParameter`, `UnusedImports`), from its checkstyle report, other rules' findings left out. About 3 seconds. Private code is file-local, so the rule "new since HEAD" fits, but unused public code is not found; whole-program options (R8's `-printusage`, Qodana) are far heavier.
- **Mutation testing:** pitest through Gradle; its Kotlin support is weaker than Java's.
- Total: the image grew from 1.23 to 1.54 GB with the JRE, detekt and knip.

## Mutation testing

Mutation testing changes the code on purpose (a `<` into `<=`, a branch removed) and checks that some test fails. A mutant no test notices shows a test that passes whatever the code does, a typical agent weakness.

- Slow, so it runs only at the final gate, and only on the lines the run changed: gremlins (`--diff`), Stryker (`mutate` with line ranges), mutmut (the changed files).
- A surviving mutant goes to the repair agent with the line and the change that survived; the fix is a test that fails for it.
- Off by default; a project switches it on.

## Sizes

Over 10 MB needs the user's approval before it goes into the image. Tools that come with the project's own `node_modules` (knip, Stryker) are not in the image.

| Tool | Size | Status |
|---|---|---|
| lizard (with `-Ecognitive`) | 12 MB | In the image, approved |
| jscpd | 47 MB | In the image, approved |
| deadcode, linked into `host` | +3.1 MB | Built |
| vulture | 0.4 MB | In the image |
| knip | 27 MB (33 MB installed) | In the image, approved 2026-12-15 |
| Java runtime (openjdk-21-jre-headless) | 194 MB | In the image, approved 2026-12-15 |
| detekt CLI | 67 MB | In the image, approved with the Java runtime |
| ktfmt | 68 MB | In the image, approved 2026-12-15 |
| gremlins, mutmut | not measured | Measure before building |

## Build plan

1. **Complexity as a capability**, plus the registry, `keel quality list|on|off|table` and `docs/quality.md`. Cognitive complexity for TS, JS and Python from lizard (done).
2. **Duplication** with jscpd, once its size is approved.
3. **`when` for checks**, and `{files}`; the gate runs them (done; the final gate still to come, with mutation testing).
4. **Dead code**, at the gate (done for Go, TS/JS, Python and Kotlin).
5. **Mutation testing**, at the final gate.
6. **Security**: gitleaks, then the pattern tools.
7. **Generic architecture rules.**

## Open questions

- Duplication's minimum size: 50 tokens as a start; jscpd's default is 50 tokens and 5 lines.
- Exported functions count like any other: a library with no `main` and no test of its own has every function dead. Such a module needs tests that use its API, or the check switched off.
- mutmut 3 has no option for line ranges; it may need to run on whole changed files.
