---
title: Security model
summary: What Keel protects against, the layers that do it, and the known gaps
order: 12
commands: [keel start, keel broker check, openshell rule get]
related: [layers, sandboxes, accounts, broker, budget, agent-homes]
---

Keel assumes the agent may make mistakes, or be talked into something by a file, a web page or a dependency it reads. It does not assume the agent is your enemy with unlimited time: some limits below are seatbelts rather than locks, and each page says which.

## What is protected

- **Your subscription:** no single session can use up the account's usage window. See [budget](budget.md).
- **Your machine:** a sandboxed agent cannot read or change files outside its project, and cannot run programs on the host except through the broker's checked tools.
- **Your other work:** other projects, your SSH keys, your shell history and your own Claude config folders are not in the sandbox.
- **Your login:** the agent can use the account through Claude Code, but never sees the token.
- **Your network:** the sandbox reaches the Claude API and the broker, nothing else.

## The layers

These are the hard limits of [layer 1](layers.md). Guidance inside the sandbox is a separate, softer layer 2 that this page does not rely on.

1. **Sandbox isolation (OpenShell).** A container with Landlock and seccomp on Linux, a VM on macOS. Only the mounts Keel lists exist inside. Landlock is a hard requirement: on a kernel without it, the sandbox is not created. See [sandboxes](sandboxes.md).
2. **Read-only project settings.** The project's `.claude`, `.codex` and `.cursor` folders, git hooks and git config are mounted read-only, so the agent cannot change its own permissions or plant a hook that runs later on the host.
3. **Read-only hooks.** The budget hooks live in managed settings in the shared agent home, mounted read-only. Managed settings take precedence over every other settings file, so the agent cannot switch them off. See [agent homes](agent-homes.md).
4. **Network policy.** Each allowed connection names a host, a port and the one program that may use it: `/usr/bin/claude` to the Claude API, `/usr/local/bin/host` to the broker. Everything else is refused and recorded.
5. **Credential placeholder.** The login is an OpenShell provider. The sandbox holds a placeholder; the proxy swaps in the real token only on Claude Code's requests to Anthropic. See [accounts](accounts.md).
6. **Broker validation.** Each host tool has its own validator: no shell, a clean environment, paths inside the sandbox's mounts, devices only after a claim, scan targets only in allowed ranges, a time limit. See [broker](broker.md).
7. **Budget.** Every tool call is checked against the session's share of the window. In a sandbox the budget state is on the host, out of reach. See [budget](budget.md).

## Where secrets live

- Account tokens: `{{config}}/tokens/`, readable only by you, and in OpenShell's gateway. Never mounted.
- Broker tokens: a sandbox gets its own token as `KEEL_HOST_TOKEN`. The broker keeps only a hash. The token identifies that sandbox and nothing more: with it, an agent can do only what its own sandbox may do.
- During `keel login`, the terminal recording that contains the new token sits in a private temporary folder and is deleted as soon as the token is read.
- Tokens are passed to `openshell` in the environment, never as command-line arguments.

## Known gaps

- **Build scripts run on the host.** `build.gradle` and `gradlew` are project files the agent can edit, and the broker runs Gradle with your rights. Review changes to build scripts before building. A host-side sandbox for builds is planned.
- **Approving refused requests widens the policy.** `openshell rule get <sandbox> --status pending` lets you allow a refused connection; once allowed, it stays allowed for that sandbox.
- **`KEEL_ACCOUNT` can be changed by the agent.** It could name another configured account to the broker and be priced with that account's calibration. It cannot use that account's login.
- **The budget on the host is a seatbelt.** On the host, the guard refuses commands and edits that change the budget, judged by what they do; a host session could still reach the budget files through a script that builds the path.
- **The budget fails open.** Without a calibration, or when the hook errors, calls are allowed.
- **Linux sandboxes share the kernel.** A kernel exploit would escape a container. On macOS each sandbox is a VM.
- **Per-session budgets only.** Many sessions together can still use up the window.
- **The agent can use the login.** Within its budget, it can send any prompt through Claude Code with your account.

## Checking it yourself

- `tests/mounts.sh` and `tests/inside.sh` (`make test`): what is and is not visible in a sandbox.
- `tests/start-e2e.sh`: a full `keel start`, including that the token appears nowhere in the sandbox.
- `tests/broker-e2e.sh`: a sandbox running host commands through the broker, and the commands it must refuse.
- `tests/host-reach.sh` (macOS): a VM sandbox reaches a host service only as the policy allows.
- `keel broker check <sandbox> -- <tool> <args>`: what the broker would run for a command, or why it refuses.

## Remote control apps

- **Happier:** a paired machine can start sessions on any machine of the account, steer other sessions and read their transcripts. Its login therefore never goes into a sandbox: Happier stays on the host and starts Claude through `keel-claude`. Happier's MCP tools reach a sandbox only through the broker, which lets through only the session's own title and goal. See [Happier and other programs](happier.md).
- **Herdr:** whoever can talk to Herdr's socket can open a pane on the host. Keel never mounts it.
- Remote control apps can also offer agents tools that act across machines. For the agent, they are just more tools: check what they can do before giving them to a sandboxed session.

