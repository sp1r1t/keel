---
title: Sandboxes
summary: Planning rooms per project folder - what they contain, reach and keep, and their life cycle
order: 5
commands: [keel start, keel stop, keel delete, keel start --recreate]
related: [sessions, accounts, agent-homes, orchestrator, security]
---

## One planning room per folder

`keel start [<folder>]` starts the planning room of a project folder (default: the current folder) and runs Claude in it.

- The first start creates it; later starts reconnect to it, starting or resuming it if needed.
- How long a start takes, measured on the Linux machine with the Docker driver:
  - first start in a folder (creates the sandbox): about 30–40 s;
  - reconnecting to a running sandbox: well under a second;
  - after `keel stop`: about 10–20 s;
  - switching account: about 20 s, because OpenShell applies login changes only every 10 s.

  So leaving a sandbox running is usually better than stopping it: an idle one uses about 25–50 MB of memory.
- While it waits, `keel start` shows a status line on a terminal: what is happening (creating, OpenShell's phase, attaching the login) and how long it has taken. Without a terminal, each step is printed once on its own line.
- Its name is fixed: `k-<folder>-<hash>`, for example `k-keel-2d017d`. The folder part is shortened to 10 characters, because OpenShell allows at most 19.
- There is one per folder and broker profile: `keel start --profile recon` in the same folder is a second sandbox.
- `keel start -- bash` opens a shell in it instead of Claude; any other command works the same way.

## What is inside

- **The project folder**, read-write, at the same path as on the host. Paths in logs and messages match inside and outside.
- **Read-only inside the project:** its `.claude`, `.codex`, `.cursor` and `.keel` folders, git hooks and git config. An agent cannot change its own project settings or plant a git hook that would run on the host.
- **The agent home:** the shared part read-only at `/etc/claude-code`, and this sandbox's writable part as `CLAUDE_CONFIG_DIR`. See [agent homes](agent-homes.md).
- **Tools from the image:** Claude Code, git, ripgrep, fd, jq, curl, Node (with npm), Go, Python (with pip and venv), a Java runtime for the Kotlin quality tools, and the `host` client. The rule for the image: a runtime of a few hundred MB belongs in it, one of gigabytes does not. Large toolchains (Android SDK, Gradle, a full JDK) are not in the image; they run on the host through the [broker](broker.md). The sandbox has no network except the Claude API, so `npm install`, `pip install` and `go get` cannot fetch packages there; install dependencies on the host, in the project folder.
- Nothing else from the host: not your home folder, not your SSH keys, not your other projects.

## What it can reach

- `claude` may reach the Claude API (`api.anthropic.com`, `platform.claude.com`, `claude.ai`).
- `host` may reach the broker, and nothing else.
- Every other program and host is refused. OpenShell records refused requests; `openshell rule get <sandbox> --status pending` lists them, and you can approve one there.

## Life cycle

- `keel stop`: stops the sandbox. Its processes end; files and history stay. The next `keel start` brings it back.
- `keel delete`: deletes the sandbox and its broker registration. The agent home (history, settings) stays, so a new sandbox for the same folder continues where this one left off.
- `keel start --recreate`: deletes and creates it again. Needed after new mounts or a new policy, which are fixed at creation. A sandbox created before the current image, or without an agent CLI this Keel version mounts, is created again by the next start on its own when no session runs in it; while sessions run, the start says so and leaves it.
- The login is not part of the sandbox: it is attached per session (see [accounts](accounts.md)), so switching accounts needs no `--recreate`.

## Platforms

- **Linux:** a container. It shares the host kernel; Landlock restricts file access and seccomp restricts system calls.
- **macOS:** a small Linux VM per sandbox (OpenShell's VM driver), running only while the sandbox runs. No always-on VM and no container engine. Mounts are virtiofs: at most 32 per sandbox, folders only. An arm64 image is still needed before `keel start` works on a Mac.

## Not built yet

- **One sandbox per worker:** not planned. All agents of a project share its factory floor; a sandbox of their own for a single brief outside a plan exists only as the development tool `keel worker run`.
- **Idle stop:** stopping a planning room automatically after a period without activity. Until then, use `keel stop`.

## Factory floor

`keel run` (see [plans and runs](orchestrator.md)) uses a second sandbox of each project, for the agents that execute plans:

- One for each project and profile, kept between plans, like the planning room. It mounts a branch's worktree (`<repo>-keel-runs/<branch>`, a fixed folder per branch) instead of your project folder, with the same protections: `.keel`, `.claude` and git hooks read-only, the same network policy, the same regulator rules. Every agent of every run is a separate process in it, so a plan starts its workers in seconds.
- The budget kind is `worker`: a smaller share of the usage window and fewer subagents than a main session (see [budget](budget.md)).
- The logins of every account a run uses are attached together, and each agent chooses its account when it starts.
- `keel run clean` deletes it, together with the worktree, when you want a fresh one (a new image, new mounts).
