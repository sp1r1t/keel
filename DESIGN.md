# Keel: design

Keel is a portable setup that runs coding agents (Claude Code first, then Codex and Cursor) in isolated sandboxes on Linux and macOS. The user decides per sandbox what each agent can see, run, reach and spend.

## Terms

- **Sandbox:** one isolated environment (a container on Linux, a VM on macOS) with its mounts, policy and profile. It exists from `create` until `delete`. In between it is either running or stopped; a stopped sandbox uses no CPU or memory.
- **Session:** one agent conversation inside a sandbox, including every subagent it starts. For Claude Code, a session is one session ID: one transcript file plus its subagent folder. Starting `claude` creates a session; `--resume` and `--continue` continue it; `/clear` starts a new one; compaction stays in the same session.
- **Keel profile:** the settings a sandbox is created with (see [Keel profiles](#keel-profiles)). Not to be confused with OpenShell's profiles, which describe credential providers.

Diagrams: [design/index.html](design/index.html).

## Goals

- One repository, cloned onto any machine, installs everything with one command.
- Each agent sees only the host folders it is given, with read-only or read-write access per folder.
- Tools come from the sandbox image; large host toolchains (Android SDK, Gradle, adb) stay on the host and are reached through the host broker.
- No single session can use up the subscription's usage window: every session has a hard token budget.
- No dependency on Docker as a product.

## Platforms

- **Linux:** OpenShell with the Podman driver. Podman runs rootless as a user service (`podman.socket`). Containers share the host kernel; no VM.
- **macOS (Apple Silicon):** OpenShell with its VM driver. Each sandbox is its own small Linux VM (libkrun on Apple's Hypervisor framework), running only while the sandbox runs: stopping or deleting the sandbox shuts its VM down. No container engine and no always-on VM on the Mac.
- Intel Macs are not supported (OpenShell supports macOS on Apple Silicon only).

Measured on a Mac (Apple Silicon, macOS 15.5) with the VM driver:

- first creation of a sandbox: about 30 seconds;
- restart of a stopped sandbox: about 3 seconds;
- memory actually used by an idle sandbox: about 250 MB of the 2 GB assigned;
- after stop or delete, only the driver process (about 25 MB) remains;
- the image cache uses about 1.3 GB of disk.

## Host requirements

- Linux: kernel 6.2 or later with Landlock, Podman 5 or later, OpenShell gateway and its Podman driver.
- macOS: OpenShell from the Homebrew formula that each OpenShell release ships (gateway as a `brew services` service, VM driver included).
- Both: the host broker as a user service (systemd on Linux, launchd on macOS).

## Image

- Base: Debian slim, built for amd64 and arm64 from one Dockerfile.
- The image is published to a registry. Linux runs it as a container; the macOS VM driver boots its files as the VM's root filesystem. The Mac needs no engine to build or run it.
- Contents: the agent CLIs, a generous set of general command-line tools (for example `git`, `fd`, `ripgrep`, `jq`, `curl`) and the small language runtimes: Node with npm, Go and Python with pip and venv. Node and Go come from their official releases, pinned and checked by SHA-256, because the distribution's versions are older than projects need.
- Rule for what goes in: a runtime of a few hundred MB is fine, one of gigabytes is not.
- Not in the image: large toolchains such as the Android SDK, JDKs, Gradle and `adb`. These run on the host through the broker.
- The sandbox has no package network, so packages (`npm install`, `go get`, `pip install`) are installed on the host, in the project folder. See the open questions.

## Protection layers

1. **Sandbox (container or VM):** decides what exists for the agent: the mounted host folders and the image's tools.
2. **OpenShell policy:** decides what the agent may do with it.
   - Files: Landlock rules for read-only and read-write paths. They apply inside mounts too: in a read-write mount, writes outside the paths the policy allows are refused.
   - Network: all traffic goes through OpenShell's proxy, allowed per program and per host. VM sandboxes have no network interface of their own.
   - System calls: seccomp.
3. **Hooks in the agent:** token budget and agent cap (hard limits), and command rules (factory only, no security boundary; see `design/regulator.md`). Layers and their split: `docs/layers.md`.

## Mounts

- Host folders are mounted at the same path as on the host, so paths match inside and outside.
- Mounting broadly and allowing narrowly works: the policy restricts access within a mount.
- Mounting `/` read-write means full trust in that sandbox. Use it only deliberately.
- Mounts are fixed when a sandbox is created; changing them means a new sandbox.
- macOS VM driver: virtiofs mounts, at most 32 per sandbox, directories only (no single files, no symlinks as sources). Single files that must be read-only (for example git pointer files of linked worktrees) are protected through the policy instead of separate mounts.

## Agent homes

Each agent CLI gets a home folder created by `keel init`, separate from the host's own agent configuration, and mounted into the sandbox:

- **Shared read-only part** (`~/.local/share/keel/homes/claude/shared`, mounted at `/etc/claude-code`): Claude Code's managed settings, which hold the budget hooks, and a `CLAUDE.md` for sandboxed agents. Managed settings take precedence over every other settings file, and the mount is read-only, so an agent cannot remove its own hooks.
- **Writable part per sandbox** (`~/.local/share/keel/homes/claude/<sandbox>`, at the same path, as `CLAUDE_CONFIG_DIR`): transcripts, session state, to-dos. Agents of one project do not see the history of other projects. Deleting a sandbox keeps it.
- **Accounts:** a Keel account is one login of a provider. Only `anthropic` exists so far (a Claude subscription; the login is a long-lived token from `claude setup-token`); the store has a provider field so others can follow.
  - `keel account add|default|remove`, `keel accounts`, `keel login [<account>]`. One account is the default; the first one added becomes it.
  - Each account links to a Claude config folder on the host (for example `~/.claude-work`), which selects its budget calibration.
  - The account is picked per session, not per sandbox: `keel start --account <name>` and `keel resume --account <name>`, the default otherwise. One sandbox can run sessions of different accounts without being recreated.
  - Each account's login is an OpenShell provider, `keel-<account>`, of Keel's own provider profile `keel-claude` (imported into the gateway on first use). `keel login` stores the token and creates or updates the provider; the token goes to `openshell` through the environment, never on a command line.
  - `keel start` attaches the account's provider to the sandbox and detaches other Keel logins (switching ends the login of sessions still running there with the other account). The agent sees only a placeholder in `CLAUDE_CODE_OAUTH_TOKEN`; the OpenShell proxy replaces it with the token in the `Authorization` header of `/usr/bin/claude`'s requests to `api.anthropic.com`, `platform.claude.com` and `claude.ai`, and nowhere else.
  - `KEEL_ACCOUNT` names the account; `host --hook` sends it to the broker, which prices the session with that account's calibration.
  - Every command asks for the values left out, with Tab completion of names and folders.
- **Budget:** `keel init` gives the homes folder the budget calibration of the account sandboxes log in with. The sandbox's hook (`host --hook`) sends each event to the broker, which keeps the budget state on the host, out of the agent's reach.

The login token is not readable by the agent: it exists only on the host and in the OpenShell gateway, and the sandbox holds a placeholder that resolves only in Claude Code's requests to Anthropic (verified by `tests/start-e2e.sh`). The agent can still use the login through Claude Code, but not take it elsewhere. `KEEL_ACCOUNT` is readable and changeable: an agent could name another configured account to the broker and be priced with that account's calibration.

Codex (`CODEX_HOME`) and Cursor get homes with the same split.

## Host broker

A small Go service on the host that runs approved host commands for sandboxes: `keel broker serve`. Sandboxes reach host programs and devices only through it; their network access is governed by the OpenShell policy instead.

- `keel broker init` writes the config from the tools it finds (Java, Android SDK, `adb`, Gradle, `nmap`, the `device` script and its phone models, the local network for `nmap`).
- `keel broker install` runs the broker as a user service, now and at login: systemd on Linux, launchd on macOS. `keel broker uninstall` removes it.
- `keel broker status` shows the service, the process, whether the address answers, the profiles, the registered sandboxes and the last log lines; it exits 3 when the broker is not up.

- Inside the sandbox, the `host` client (a separate small binary) sends the command words, the working folder and the sandbox's token, for example `host gradle :app:assembleDebug`.
- The broker listens on the host's loopback only (`127.0.0.1:7777`); it refuses to start on any other address.
- Sandboxes reach it at `host.openshell.internal` (198.18.0.2), which OpenShell maps to the host, loopback included. This works the same with the VM driver on macOS and with containers on Linux.
- The network policy allows only the `host` program, and only the broker's port. Other programs and ports are refused, also when they bypass the proxy (`tests/host-reach.sh`).
- `keel broker add <sandbox> --profile <p> --mount <path>[:ro]` registers a sandbox and prints its token. The token reaches the sandbox as `KEEL_HOST_TOKEN`. The broker stores only a hash of it, in Keel's state folder.
- The token identifies the sandbox, and with it its profile and mounts.
- `keel broker check <sandbox> -- <command>` shows what a command would run, or why it is refused.
- Protocol: one HTTP request per command. The reply streams JSON lines: start, waiting for a lock, still running (every 20 seconds), and finally the exit code, the last lines and the log path.

Rules:

- Commands run without a shell, exactly as given, with a clean environment (`PATH`, `HOME` and what the config lists, for example `JAVA_HOME`, `ANDROID_HOME`).
- Each tool has its own validator in the broker. A profile lists the tools it may use.
- The working folder, and every file argument, must lie inside the sandbox's mounts; files the command writes must lie inside a read-write mount. Paths are resolved through symlinks first.
- `gradle`: runs the project's `./gradlew`, otherwise the configured Gradle. Options that point Gradle at files outside the project (init scripts, settings file, Gradle user home) are refused. One build per project at a time; a second one waits.
- `adb`: needs `-s <serial>` of a device the sandbox has claimed (holder = sandbox name, read from the device register). Phones are registered by name, so the config maps each phone name to its model. `adb install`, `root`, `remount` and other host or server options are refused; installs go through `device install`.
- `device`: `claim`, `release`, `install`, `status`; `--as` is always the sandbox's name.
- `nmap`: targets must be IPs or CIDR ranges inside the profile's ranges; only the profile's scan types; no scripts, no target files.
- `serve`: `start`, `stop`, `list`. Lets the user open a server the agent runs in the sandbox (a static page, a dev server). The broker claims a host port (through `device port claim` under `<sandbox>-serve`, else the first free one of `tools.serve.ports`, 8800-8899) and runs `openshell forward start <bind>:<port> <sandbox> --background`, an `ssh -L` to the same port on the sandbox's loopback. The agent starts its server on `127.0.0.1:<port>` and gives the user the link. The host side binds to loopback; a profile with `"serve_lan": true` binds to the host's LAN address (or `tools.serve.bind`), so a phone on the same network can open it. One forward per sandbox. It ends after the tool's time limit (72 hours by default), on `host serve stop`, on `keel stop` or `keel delete`, and when the sandbox is removed from the registry. Nothing from the project runs on the host, and the forward only carries requests in: the sandbox still cannot open connections. The forwards are kept in `serves.json` next to the registry; every five minutes the broker ends the expired ones and starts again those that died (a broker restart ends them, as they run in its service).
- Time limit per tool; at the limit, the whole process group is stopped. A command also stops when the client goes away.
- Full output goes to `<mount>/.keel/logs/` in the project; the agent receives the exit code and the last lines (`host --tail N`).
- Config and registry are read on every request, so changes apply without a restart.

Tested by `tests/broker-e2e.sh` in a real sandbox on both platforms.

Build scripts such as `build.gradle` (and `gradlew` itself) run on the host with the user's rights, and the agent can edit them. Running host builds inside a host-side sandbox (`bwrap` on Linux, `sandbox-exec` on macOS) is a later step.

## Remote control (Happier)

- Happier stays on the host; only the agent runs in the sandbox. A Happier launch profile sets `HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude`, so the session's Claude runs through `keel agent claude` in the folder's sandbox. The choice is per session.
- Happier inside the sandbox was rejected: a paired machine can start sessions on any machine of the account (the host included), steer other sessions and read all transcripts.
- Happier's MCP server reaches the sandbox only through the broker (`/v1/mcp/<route>`), which passes the session's own tools (title, goal) and refuses the rest, `action_execute` above all.
- Transcripts are hard-linked into the host's config dir so Happier can resume a session; never symbolic links, which the agent could point at host files.
- Details: docs/happier.md.

## Token budget

The budget hook is `keel budget hook`, part of the `keel` command (Go, in `cli/`, installed to `~/.local/bin/keel`). It runs as a `PreToolUse` hook on every tool call and as a `SubagentStart` and `SubagentStop` hook. It applies to sandboxed sessions and to regular sessions on the host alike.

### Unit and window

- The budget is a share of the account's 5-hour usage window, counted over the last 5 hours (rolling).
- Usage is priced in API dollars: input, output, cache reads, and cache writes at 1.25 times the input price, per model.
- Each account has a calibration, dollars per 1% of its window, taken from the usage-pacer history. Max 5x (`~/.claude-7bit`): $0.742 per 1%, about $74 per window. Pro (`~/.claude`): $0.134. Team (`~/.claude-work`): $0.158.
- The account is the part of the transcript path before `/projects/`.

### Limits

- `main` sessions get 25% of the window, `worker` sessions 10%. The environment variable `KEEL_KIND` selects the kind; without it, a session counts as `main`.
- A session's usage is its main transcript plus every subagent transcript in its session folder. Resuming a session keeps its history; usage older than 5 hours drops out, so a stopped session can continue in the next window.
- Over budget, the hook denies every tool call with the instruction to write a short handoff note and stop.
- The user grants more at once with `keel budget grant <session> <percent>`. A grant lasts for one window. `keel budget status <session>` shows usage, limit, grants and running agents; `keel sessions` lists every session with usage in the window, with its title, project, usage, limit and running agents.

### Subagents

- `main` sessions may run 4 subagents at once, `worker` sessions 2.
- A new subagent is refused when the cap is reached, or when the session has used 90% of its limit.
- An approved `Agent` call is recorded as pending until its `SubagentStart` arrives (at most 120 seconds), so parallel calls in one reply count against the cap.
- A subagent whose transcript has not changed for 20 minutes no longer counts as running.

### Protection

- Tool calls that mention `budget grant`, `~/.config/keel` or `~/.local/state/keel` are denied: budget settings and grants belong to the user.

### Files

- Configuration: `~/.config/keel/budget.json` (window, kinds, account calibrations, prices).
- State: `~/.local/state/keel/budget/<session>.json`, guarded by a file lock. Transcripts are read from the last stored position, so a check takes about 5 ms after the first one.
- Without a calibration for the account, or on an error, the hook allows the call and logs to stderr.

### Limitations

- A reply's usage reaches the transcript only after its tool calls run, so the hook sees usage up to the previous reply. A session can go over its budget by one reply, and all tool calls of one reply pass or fail together.
- A reply already being generated cannot be interrupted.
- Codex gets the same hook (`PreToolUse` deny, usage from its session files). Cursor gets the agent cap; a token budget needs a local usage source, which is not yet known.

## Keel profiles

A Keel profile bundles everything one kind of work needs:

- `kind`: `main` or `worker` (see [Sandbox kinds](#sandbox-kinds));

- mounts with read-only or read-write access;
- OpenShell policy (files, network);
- broker allowlist;
- token budget and maximum number of agents running at once;
- which agent home to use.

## Sandbox kinds

- **Planning room** (`kind: main`), started with `keel start [<folder>]`: one per folder and profile, with a fixed name, so the user reconnects to the same sandbox. Interactive. Holds the main agent across many sessions. Keel stops it after the profile's `idle_stop` time without activity (OpenShell has no idle stop of its own); it restarts in seconds. Its history lives in the mounted home, so it survives a rebuilt sandbox.
- **Factory floor** (`kind: worker`): many can exist at once, with generated names. Started with a brief and runs on its own (`claude -p`). Created with OpenShell's `--no-keep`, so it is deleted when its session ends. Usually mounts only its own git worktree.

Resuming a session after a long pause loads its whole context again at full price. Long-lived workers that get resumed are avoided.

`keel resume <session>` continues a sandbox session in its sandbox and folder, starting the sandbox if needed; `keel resume` alone opens Claude's session picker in the current folder's sandbox. Session IDs complete in the shell. For a session idle longer than an hour, it first shows the cost of reading the conversation again (tokens, API dollars, share of the window) and asks.

## Setup repository

- `make install-host`: installs OpenShell and the engine for the platform, writes the gateway configuration, installs the broker service, pulls the image and runs `make test`.
- `make init`: creates the agent homes.
- `make test`: checks isolation and mounting in fresh sandboxes.

## Open questions

- A budget across all sessions of one planning room, so that many sessions together cannot use up the usage window.
- Whether OpenShell sandbox templates can hold the OpenShell part of a Keel profile (image, policy, mounts).
- Whether a main agent may start factory floors itself (needs gateway access from inside a sandbox).
- How Happier starts sandboxed sessions instead of plain `claude`.
- Whether `adb` through the broker requires a device claimed by the calling sandbox now, or with the later move of device locking into the broker.
- The macOS gateway's `config preflight` rejects a valid VM configuration although the gateway runs with it.

## Build order

1. Token budget hook for Claude (built; active for `~/.claude-7bit` and `~/.claude-work`; `keel` CLI with zsh and bash completion).
2. Host reachability test (done: `tests/host-reach.sh` passes on macOS with the VM driver and on Linux).
3. Host broker with `gradle`, `adb`, `device` and `nmap` (built and tested on both platforms; running as a service on the Linux host).
4. Planning room: `keel init`, accounts (`keel account`, `keel login`), `keel start|stop|delete|resume` with the Debian slim image (`image/Dockerfile`, `make keel-image`), agent homes and budget through the broker (done on Linux; `tests/start-e2e.sh`). Not yet: `idle_stop`, macOS (needs an arm64 image), Keel profiles beyond the broker profile.
5. Setup repository: Debian slim image in a registry, Podman on Linux, VM driver on macOS, `make install-host`, `make init`, profiles.
6. Codex, then Cursor.
