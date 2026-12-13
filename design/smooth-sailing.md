# Smooth sailing

Status: designed, not built.

Keel's promise is smooth sailing with reasonable safety guards: an agent works without stopping for prompts, refusals or setup chores, and the sandbox, the broker and the budget keep it safe. The Fox Hop tutorial (see `design/tutorials.md`) measured where Keel falls short of that. This design removes those points. The rate limit per account is already dropped (see `design/budgeteer.md`, Limits).

## 1. Tool calls: a standard whitelist that grows

**Today:** the regulator allows only read-only tools. Every other command has no rule, and Claude Code decides: the planning room runs in bypass mode, so it runs; a worker runs in `acceptEdits` mode with nobody to ask, so it is refused. In the tutorial run, 17 worker tool calls were refused (sed, prettier, heredocs, pipes), each a wasted turn.

**Design:**

- **Standard rules, built in**, the same in every project and listed by `keel regulate list` as `standard`:
  - editing and formatting files: `sed`, `awk`, `perl -pe`/`-pi`, `tr`, `cut`, `paste`, `prettier`, `eslint --fix`, `gofmt`, `goimports`, `black`, `ruff format`, `rustfmt`, `ktlint -F`, `mkdir`, `touch`, `cp`, `mv`, `rm` without `-r`, `chmod` without `-R`;
  - running and testing the toolchains Keel knows: `node`, `node --test`, `npm test`, `npm run *`, `npx` of a tool in `node_modules/.bin`, `jest`, `vitest`, `tsc`, `go build|test|vet|run`, `python`/`python3` on a file, `pytest`, `ruff check`, `mypy`, `cargo build|test|check|clippy`;
  - reading and inspecting, as today.
  Paths are not checked by the regulator; the sandbox's mounts are the limit, as before.
- **The order stays:** role denies, then the project's and the user's denies and asks, then the built-in denies, then allows (project, user, standard, built-in). A project can still deny a standard command.
- **Workers run in bypass mode.** Claude Code's own shell checks (the heredoc refusals) then no longer apply; the regulator, which runs as Keel's PreToolUse hook and whose deny holds in bypass mode, decides alone.
- **A command no rule allows is refused for agents that have nobody to ask** (worker, gate, check), with the reason "not on the allow list; the run report lists it so the user can allow it". The planning room keeps bypass mode: a command without a rule runs there, as today.
- **The list grows from real runs.** The run report has a section "Commands refused for lack of a rule", one line per distinct command pattern, and ends with one line that allows them all:
  `keel regulate add allow "<pattern>" "<pattern>" … --project <folder>`.
  `keel regulate add` takes several patterns for this.
- **Worker instructions** say up front: write files with the Edit and Write tools, never through the shell; formatting runs by itself after each edit.

## 2. No welcome screens

**Today:** each sandbox gets a fresh Claude Code settings folder. Claude keeps first-run state in `.claude.json` inside it (first run done, theme, trusted folders, accepted bypass mode). Keel never fills it in, so every new sandbox shows four screens: theme, security notes, folder trust and the bypass warning; the last two default to "No, exit".

**Design:** when Keel creates or starts a sandbox's agent home, it merges into that home's `.claude.json`: `hasCompletedOnboarding: true`, `theme` copied from the user's own `~/.claude.json` (default `dark`), `bypassPermissionsModeAccepted: true`, and for the sandbox's project path `hasTrustDialogAccepted: true`. Existing keys are kept; only these are set. Workers' homes get the same.

## 3. Project setup in one command

**Today:** the user writes the gate makefile by hand, must know the goal names, and adds regulator rules one by one.

**Design:** `keel checks init` is the one setup command. From the files it finds, it writes:

- `.keel/setup` and `.keel/checks.json`, as today;
- **the gate goals**: if the project has no `workflow-serial-gate` and `workflow-final-gate`, it appends them to the makefile (or creates one) from the toolchain: syntax check and unit tests for the serial gate, everything for the final gate. Existing goals are never changed;
- **project regulator rules** only for what the standard rules do not cover (for example a project's own `make` goals or scripts);
- a summary of what it wrote, and the line to commit.

`keel start` in a project without `.keel/` offers to run it.

## 4. Budget status finds every session

**Today:** `keel budget status` looks for a transcript in the account folders only, so it never finds sandboxed sessions (workers, planning rooms), whose transcripts live in Keel's agent homes. It also needs the full session ID, while `keel budget sessions` prints 8 characters.

**Design:** status looks the session up in the registry, which knows every session and its transcript path, and accepts any unique prefix of the ID. With several matches it lists them. The grant, set and revoke commands take a prefix the same way. `keel sessions` lists sandboxed planning-room sessions too.

## 5. Questions worth asking

**Today:** `/impact-analysis` asks until "every significant ambiguity is resolved", and classifies every out-of-scope item with the user. For Fox Hop that was three rounds; about half the questions (frame timing, hit boxes, hidden tab, restart delay, the scope round) were decisions the agent could make itself.

**Design:** a question is asked only when all three hold:

1. the answer changes what the user sees or the shape of the plan;
2. the brief, the code and common practice do not settle it;
3. the options differ in a way the user can judge.

Everything else the agent decides itself and lists in the analysis under **Decided without asking**, one line each with the reason, so the user can object. Out-of-scope items are classified by the agent and shown in the same list; the user is asked only about an item the brief names. There is no fixed number of rounds; a small change often needs one round or none.

## 6. A budget guard that blocks actions, not words

**Today:** the guard refuses any tool call whose input contains the grant, set or revoke command or Keel's config or state path, including a Write of documentation that mentions them.

**Design:** the guard looks at what a tool call does:

- **Bash:** refused when a command in the line (parsed like the regulator does) runs the grant, set or revoke command, or writes to Keel's config or state folder (redirections, `cp`, `mv`, `rm`, `tee`, editors, `sed -i`).
- **Edit, MultiEdit, Write:** refused when the target file is in Keel's config or state folder. The content is not checked.
- Reading those folders stays allowed.

## Verification

The Fox Hop tutorial is run again from an empty folder after these changes. Target: no welcome screens, setup in one command plus `npm install`, at most one refused worker tool call, budget status works for every session in the run, and the planning questions are each ones the user could not have left to the agent.
