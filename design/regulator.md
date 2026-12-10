# Keel regulator: design

Status: built for Claude Code in sandboxes: the engine (`cli/regulator.go`), `keel regulate explain`, and the check in the broker's hook. Project rules (`.keel/regulator.json`, `keel regulate init`), a user-level file next to the budget config, and the commands `list`, `add`, `remove`, `edit` and `explain` are built too. Roles are built too (`worker`, `gate`, `check`, set by `KEEL_ROLE`; deny rules only, no catch-all deny yet). Not built yet: wait-loop detection, Codex and Cursor.

Differences from the plan above, found while building:

- The parser drops comments, so there is no rule for `#` lines; they are harmless.
- `export` parses as a declaration, not a command, and is turned into a command by hand.
- Unterminated heredocs are accepted by the parser, as Bash does.
- The project rules file is JSON, not TOML: the standard library reads it, and `mvdan.cc/sh/v3` is already Keel's first dependency.
- `keel regulate explain --role <r>` traces a decision for a role. The hook takes the role from `KEEL_ROLE`, which the `host` client sends to the broker.

## Purpose

The regulator is layer 2 of Keel (see `docs/layers.md`): part of the factory inside the sandbox. It makes an agent work smoothly by deciding, for each shell command it runs, whether to let it through, ask the user, or refuse it with advice.

It is **not** a security boundary. The sandbox (layer 1) already contains the damage. A rule that is wrong, too loose or bypassed must cost at most a wasted step. This sets the design:

- Rules may be opinionated project conventions, not only dangerous-command lists.
- The engine may fail open: an internal error gives no decision, never a block on its own.
- No rule is ever the only thing standing between the agent and the host.

## Goals

- Fewer approval prompts: routine commands run silently.
- Fewer wasted turns: a refusal says what to run instead, so the agent corrects in one step.
- Fewer tokens: the agent stops trying variants of a refused command.
- One rule language for the shell commands of the agent and, later, the broker's host tools.
- Works for Claude Code, Codex and Cursor where their hooks allow it.
- Per project: a project adds or overrides rules without rebuilding Keel.

## Non-goals

- Protecting the host. That is the sandbox's and the broker's job.
- Judging file edits or network use. Those have their own layers.
- Replacing the agent's own permission prompts where the agent has no hook.

## Reference

Modelled on the regulator in the Software Factory Workshop (`factory-setup/` of github.com/gojko/software-factory-workshop, MIT), a Claude Code `PreToolUse` hook written in JavaScript. We keep its decision model and its idea that a refusal teaches. We change where it runs, how it parses, and how many agents it serves. Other open-source Claude Code command hooks exist (longline, cc-toolgate, hook-rs, destructive_command_guard); none covers several agents behind a sandbox.

## Decision model

1. Parse the command into a tree of simple commands. A simple command is a program and its arguments.
2. Look through wrappers: `time`, `nohup`, `nice`, `stdbuf`, `xargs`, `env`, `timeout`, `command`, and `bash -c '...'`, which is parsed again.
3. Read a system path prefix as the program name: `/usr/bin/git` is `git`.
4. Find every simple command, including those inside `$(...)`, backticks, `<(...)`, subshells, loops and functions.
5. Check each against the ordered rule list. The first rule that matches decides that command: allow, ask or deny.
6. Combine: any deny denies the whole line; else any ask asks; else, if every command was allowed, allow; else no decision, and the agent's own permission prompt applies.

A deny carries a reason written to the agent. Reasons are short, imperative and say what to do instead. Rules that apply to an agent role must be tested for this.

A command the parser cannot read (unbalanced quotes, a construct it does not support) is denied with a reason that says how to rewrite it.

## Parser

Use `mvdan.cc/sh/v3` (Bash variant): pure Go, no cgo, the parser behind `shfmt`.

A spike (parsing ten commands) confirmed that it:

- splits `&&`, `||`, `;`, `|` into separate commands;
- finds commands hidden in `$(...)`, in heredoc bodies, in `<(...)` and in loops;
- marks background commands;
- reports unbalanced quotes as an error with a position.

It does not open `bash -c '...'`: the script is a plain string, which the regulator parses again. A variable in command position (`$cmd -rf x`) appears as a word starting with `$`, so a rule can refuse it.

Tree-sitter was considered and rejected: its Go bindings need cgo, which makes static builds for Linux and macOS harder. It stays an option if mvdan.cc/sh proves too weak.

To check before building: run Gojko's regulator test cases through the parser and compare results (see Build plan).

## Where it runs

Keel already routes agent hooks to the host: the hook in the sandbox is `host --hook`, which posts the event to the broker at `/v1/hook`, where the budget check runs.

The regulator becomes a second check in the same handler:

- Rules and state stay on the host, out of the agent's reach, and the hook that calls them lives in read-only managed settings.
- One round trip per tool call; the engine is fast, so the cost is small.
- Budget first, then regulator: an over-budget session is refused before any rule runs.
- The broker's own validators for host tools can later use the same engine, so `host gradle ...` and a shell `gradle` follow one language.

Agent support:

- **Claude Code:** `PreToolUse` on `Bash`. Already wired for the budget.
- **Codex:** `PreToolUse` deny, already used for the budget.
- **Cursor:** to be verified; Cursor has a shell-execution hook in recent versions. If it does not support deny with a reason, the regulator is not offered there.

Known weakness, taken from the reference: a hook sees only the command the agent sends, not what a `make` recipe or a script runs. The regulator does not try to solve this; the sandbox covers it.

## Rules

A rule has an id, a decision (`allow`, `ask`, `deny`), a reason, a matcher on the parsed command (program, subcommand, flags, arguments) and an optional condition on the context: the agent kind, the role, the profile.

Order matters: role rules first, then specific denies, then allow-lists, then the role catch-all. The first match wins. Tests check the order.

### Default rule set

Kept small. It covers what any project needs; everything else is project configuration.

- **Allow, no prompt:** read and inspect tools (`cat`, `ls`, `grep`, `rg`, `find`, `head`, `tail`, `wc`, `diff`, `jq`, `stat`); read-only git (`status`, `diff`, `log`, `show`, `blame`, `grep`, `ls-files`, `stash list`); the project's test and lint commands, named in the project's rules.
- **Ask:** git that changes local state (`add`, `commit`, `checkout`, `stash`, `revert`, `reset`), package installs.
- **Deny with advice:**
  - git that talks to a remote (`push`, `pull`, `fetch`, `clone`): "Give the user the command to run, in a copy block."
  - `sudo`.
  - A variable as the command word: "Write the command inline."
  - Waits over 30 seconds, and loops that cannot end early: "Run in the foreground with a timeout, or schedule a later check."
  - `export X=1`: "Prefix the command with X=1 instead."
  - `#` comment lines inside a command.
  - Interpreters fed a script on stdin: "Write the script to a file and run it."

### Project rules

A project file, `.keel/regulator.json`, adds rules in a small declarative form: `allow`, `ask` and `deny` lists of commands matched word by word (`*` matches one word), with a reason for each ask and deny. The sandbox mounts `.keel` read-only like the project's other settings, and the broker reads the file on each hook call, so changes apply at once. A project cannot allow what the default rules deny.

Because the agent can propose edits to the file but not apply them (the mount is read-only), the loop for adding a rule is: the agent asks you; you add the rule, or the agent drafts it and you apply it. The reference does the same: "ask Claude to add a rule each time it asks you for approval".

### Roles (later, with the orchestrator)

Role rules only matter when several agents work at once. A role is set by the session's kind and the agent's type:

- **worker:** runs the tests and lint for its own files only; no wider run, no whole-tree build, no git that records state. Reason: a wider command reads files sibling workers are changing.
- **gate:** runs only the project's gate commands.
- **checker:** read-only.
- Any workflow agent is denied everything not allowed, and never prompted. The reason tells it to report `blocked` and name the command, not to try a variant.

## Explaining decisions

`keel regulate explain [--role <r>] <command>` prints the parse (each simple command), the rule that decided each, and the merged decision. It runs without a sandbox, so a rule can be tested before it is used. This replaces the reference's `/regulator` command and `debug.js`.

Every decision on the broker is logged like other broker requests (`allowed`, `asked`, `denied: <rule id>`), so `keel broker status` shows what was refused lately.

## Failure behaviour

- Engine error or timeout: no decision (the agent's own prompt applies), logged.
- Unreadable command: deny with a rewrite hint.
- No rule matches: no decision for the main session; deny for workflow roles.
- Broker unreachable: the existing hook behaviour applies.

## Quality checks (separate component, see `design/quality-checks.md`)

The linter hook is its own piece, not part of the regulator, but it shares the plumbing:

- A `PostToolUse` hook on edits runs the project's linter on the changed file and returns the errors to the agent.
- The agent turns repeated review comments into new lint rules, so the same mistake is caught by a script next time.
- The linter's own configuration is protected: an agent that edits it to switch off a rule is refused. This is a regulator-style rule on file edits and belongs to the quality checks.

Design of this component is a separate document.

## Build plan

1. **Parity spike.** Port the reference's test cases (`factory-setup/workspace/.claude/workflow/tests/regulator/`) into a Go test over `mvdan.cc/sh`. Record where results differ. Decide: parser stays, or fall back.
2. **Engine.** Package in `cli/` (or its own module): parse, unwrap, evaluate, merge; default rule set; table-driven tests with one case per rule.
3. **`keel regulate explain`.**
4. **Hook.** Call the engine from the broker's `/v1/hook` after the budget check, for Claude, then Codex. Log decisions.
5. **Project rules file**, read per call, with documentation in `keel docs`.
6. **Roles** with the orchestrator.

## Open questions

- Should `ask` in a sandbox reach the user through Happier (so a phone gets the question), or only through the agent's own prompt?
- Does the Cursor shell hook allow deny with a reason?
- Should the default allow-list be per broker profile (an `android` project allows `adb` shapes, a `recon` one allows `nmap` shapes)?
