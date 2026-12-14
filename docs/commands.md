---
title: Command reference
summary: Every keel command and option, and the host client inside sandboxes
order: 14
commands: [keel, host]
related: [overview, install, files]
---

`keel <command> -h` prints the same help in the terminal. Session IDs, accounts, sandboxes and topics complete in the shell (see [installing](install.md)).

## Setup

- `keel init [--account <claude config dir>]`: create or update the shared agent home (managed settings with the budget hooks, `CLAUDE.md`). See [agent homes](agent-homes.md).
- `keel autocomplete [zsh|bash] [--path <file>]`: install or update the shell completion; says whether it was installed, updated or already up to date. Run it after every new `keel`.
- `keel completion zsh|bash`: print a shell completion script.

## Regulator

- `keel regulate list [--global] [--project <folder>]`: every rule in the order it is checked, with its source (project, global, default).
- `keel regulate add allow|ask|deny <command> [--reason <text>] [--global]`: add a rule; asks for what is left out.
- `keel regulate remove [allow|ask|deny] <command> [--global]`: remove a rule.
- `keel regulate edit [--global]`: edit the rules file in `$EDITOR`; saved only if valid.
- `keel regulate explain [--role <role>] [--project <folder>] <command>`: show how a command line is read and decided.
- `keel regulate init [<folder>]`: write a starter `.keel/regulator.json`. See [regulator](regulator.md).

## Quality checks

- `keel checks list [--global]`: the checks, with their files and commands.
- `keel checks add <id> --files <globs> [--format] [--fix "<command>"] [--fail-on-output] [--timeout <s>] [--global] -- <command>`: add a check; `{file}` is the edited file.
- `keel checks remove <id> [--global]`, `keel checks edit [--global]`, `keel checks run <file>`, `keel checks init [<folder>]`. See [checks](checks.md).
- `keel quality list|on|off|table`: switch quality capabilities (complexity, and later duplication, dead code, mutation testing) on and off. See [quality](quality.md).

## Plans and runs

- `keel plan check <plan>`: report every structural fault of a plan; exit 1 if there is one. `keel plan stages <plan>` shows the groups and stages of a run. A plan is a path or a name for `plans/<name>.md`.
- `keel run <plan> [--account <a>] [--check-account <a>] [--parallel <n>] [--model <m>] [--gate <cmd>] [--final-gate <cmd>] [--max-usd <n>] [--clean]`: execute a plan with worker agents on a branch `keel/<name>` (or `--branch`), in that branch's factory floor, which stays; `keel run status <plan>` shows what is complete; `keel run clean [<folder>]` removes the branch worktrees and factory floors. See [plans and runs](orchestrator.md).
- `keel branch [list]`, `keel branch merge <name> [--into <b>] [--keep]`, `keel branch drop <name> [--force]`: the `keel/` branches plans run on; merge brings the base's new commits into the branch, runs the final gate and fast-forwards the base. See [branches](orchestrator.md#branches).
- `keel worker run [--worktree <folder>] [--role worker|gate|check] [--allow <files>] -- <prompt>`: run one agent in a factory floor; a development tool.

## Accounts

- `keel accounts`: list accounts: default, provider, config folder, login state, usage in the window. Same as `keel account list`.
- `keel account add [<name>] [--provider anthropic] [--config-dir <dir>]`: add an account; asks for what you leave out, then offers to log in.
- `keel account default [<name>]`: make an account the default.
- `keel account remove [<name>] [-y]`: remove an account, its token and its OpenShell provider.
- `keel login [<account>]`: run `claude setup-token` and store the token. See [accounts](accounts.md).

## Sandboxes

- `keel start [--account <a>] [--profile <p>] [--recreate] [<folder>] [-- <command>...]`: start the folder's planning room (default: the current folder) and run Claude, or the command after `--`, in it.
  - `--account`: the session's login (default: the default account).
  - `--profile`: the broker profile (default: `android`). Another profile means another sandbox.
  - `--recreate`: delete and create the sandbox again, for a new image, mounts or policy.
- `keel stop [--profile <p>] [<folder>]`: stop it. Files and history stay.
- `keel delete [--profile <p>] [<folder>]`: delete it and its broker registration. The agent home stays.

See [sandboxes](sandboxes.md).

## Sessions

- `keel sessions [--all] [--ids] [<words>...]`: sessions with usage in the window, newest first. `--all` adds the others; `--ids` prints tab-separated lines for completion. With words, it searches all sessions for those whose ID, account, project or title contain every word.
- `keel sessions prune [--older-than 30d] [--yes]`: delete Keel's budget state of sessions inactive for longer, or whose transcript is gone. Lists and asks first.
- `keel resume [--account <a>] <session> [--yes]`: continue a sandbox session in its sandbox and folder. Asks first when the session's cache has expired; `--yes` skips that.
- `keel resume [--account <a>] [<folder>]`: Claude's session picker in the folder's planning room.
- `keel resume --ids`: list sandbox sessions, for completion.

See [sessions](sessions.md).

## Budget

- `keel budget status <session>`: usage, limit, grants and running subagents of one session, plus its tokens (input split into cache read, cache write and uncached, and output) for the whole session and for the current window.
- `{{grant}} <session> <percent>`: give a session more percentage points for one window.
- `{{set}} <session> <percent>`: fix a session's limit at exactly that value, replacing its kind's limit and grants, until revoked. `0` stops the session at its next tool call.
- `{{revoke}} <session>`: remove a session's grants and fixed limit; its kind's limit applies again.
- `keel budget hook`: the Claude Code hook; reads the event as JSON on stdin.

Environment: `KEEL_KIND` (`main` or `worker`), `KEEL_BUDGET_PCT` (limit in percent, overrides the kind), `KEEL_BUDGET_CONFIG` (another config file). See [budget](budget.md).

## Other programs

- `keel agent claude [claude arguments]`, also `keel-claude`: Claude Code in the folder's sandbox, for programs that start Claude themselves, such as Happier (`HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude`). See [Happier and other programs](happier.md).
- `keel agent cursor [cursor-agent arguments]`, also `keel-cursor`: the host's Cursor CLI in the folder's sandbox, logged in with the host's Cursor login through an OpenShell provider (`HAPPIER_CURSOR_PATH=~/.local/bin/keel-cursor`). See [Happier and other programs](happier.md#cursor).
- `keel agent codex [codex arguments]`, also `keel-codex`: the host's Codex in the folder's sandbox, logged in with the host's ChatGPT login, which Keel refreshes on the host (`HAPPIER_CODEX_APP_SERVER_BIN=~/.local/bin/keel-codex`). See [Happier and other programs](happier.md#codex).

## Broker

- `keel broker init [--force] [--print]`: write the broker config from the tools found on this machine.
- `keel broker install` / `uninstall`: run the broker as a user service, or remove the service.
- `keel broker status [--logs N]`: service, process, address, profiles, sandboxes and the last N log lines. Exits 3 when the broker is not up.
- `keel broker serve`: run the broker in the foreground.
- `keel broker add <sandbox> --profile <p> [--kind main|worker] --mount <path>[:ro] ...`: register a sandbox and print its token. `keel start` does this for you.
- `keel broker remove <sandbox>`: forget a sandbox and its token.
- `keel broker list`: the registered sandboxes.
- `keel broker check <sandbox> [--cwd <dir>] -- <tool> <args>...`: what a command would run, or why it is refused.

Environment: `KEEL_BROKER_CONFIG`, `KEEL_BROKER_REGISTRY`. See [broker](broker.md).

## Documentation

- `keel docs`: the topics with a one-line summary.
- `keel docs <topic>`: one topic; any unique prefix works. In a terminal it opens with colours in `$PAGER` (default `less -RFX`); `--plain`, `NO_COLOR` or piping gives plain markdown.
- `keel docs search <words>...`: lines in all topics that contain all the words.
- `keel docs --json [<topic>]`: the same as JSON: title, summary, commands, related topics, sections.
- `keel docs export <folder>`: write the pages as markdown with this machine's paths, for `make docs`.

## Inside a sandbox: `host`

- `host <tool> <args>...`: run `gradle`, `adb`, `device` or `nmap` on the host through the broker.
- `host --tail N <tool> <args>...`: show the last N lines of output instead of 40.
- `host --hook`: the budget hook in sandboxes, set in the managed settings.
- `keel-plan check <plan>` and `keel-plan stages <plan>`: the plan checker of `keel plan`, for an agent that writes a plan.

Its environment, set by `keel start`: `KEEL_HOST_URL`, `KEEL_HOST_TOKEN`, `KEEL_SANDBOX`; per session `KEEL_ACCOUNT`.

## Make targets

- `make install-cli`: build `keel` into `~/.local/bin`.
- `make keel-image`: build the sandbox image `keel:latest`.
- `make docs`: these pages as HTML in `docs/site/`.
