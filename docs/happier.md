---
title: Happier and other programs
summary: Steer sandboxed Claude, Cursor and Codex sessions from the Happier app; why Happier stays on the host
order: 10
commands: [keel agent claude, keel-claude, keel agent cursor, keel-cursor, keel agent codex, keel-codex]
related: [sandboxes, broker, security, accounts]
---

## The idea

[Happier](https://happier.dev) lets you steer coding agents from your phone: messages, images, voice. Its CLI runs on the machine, starts the agent as a subprocess and relays everything to the Happier server and the app.

With Keel, **Happier stays on the host and only the agent runs in the sandbox.** Happier starts Claude through `keel-claude` instead of `claude`, and `keel-claude` runs Claude in the folder's sandbox. Happier talks to Claude over stdin and stdout as usual, so the app works the same.

## Overview

**Keel works without Happier.** Sandboxes, budgets, plans and runs, checks and the registry live on the machine. Happier is an optional front end: it lets you see and steer the agents from the Happier app.

### What Happier provides

Happier is a separate product: an app (phone and web) and a program on each computer, joined through Happier's server under your Happier account.

- **The app:** your sessions on all machines, a chat with each, starting new ones, push notifications.
- **On each computer:** the `happier` command, which starts a session in the terminal that the app can also steer; a background service (the daemon) that starts sessions when the app asks; `happier session create|send|status|stop|archive|resume|history`; `happier notify` for push notifications.
- **Launch profiles:** saved settings in the app, mostly environment variables, applied when a session starts, on every machine of the account.
- **Two variables Keel relies on:** `HAPPIER_CLAUDE_PATH`, the program Happier starts instead of `claude`, and `HAPPIER_SESSION_ID`, which Happier gives each session.
- **An MCP server per session:** tools for the agent, such as setting its title or goal, and `action_execute`, the entry to all of Happier's actions, including starting a session on another machine.

### Where Keel and Happier meet

Keel has no Happier setting of its own: it uses the `happier` command if the machine has one, and the session ID if a session has one.

1. **Starting:** Happier starts `keel-claude` instead of `claude`, so the agent runs in the folder's sandbox. A launch profile does this, or `keel start --happier` (see [Setting it up](#setting-it-up)).
2. **Restarting:** when Happier restarts a stopped session it forgets how the session was started. `keel happier install` makes the daemon start `keel-claude-auto`, which puts Keel's sessions back into their sandbox (see [Restarts](#restarts-keel-happier-install)).
3. **Happier's tools:** the session's MCP server reaches the sandbox only through Keel's broker, and only the title and goal tools get through (see [Happier's MCP tools](#happiers-mcp-tools)).
4. **Transcripts:** the agent writes its conversation inside the sandbox; `keel-claude` links it into the host's Claude folder, where Happier reads it to show and resume the session.
5. **Waking:** the budget hook passes the session's Happier ID to the broker, which accepts it only from the sandbox it was registered for. When budget is free again, the broker sends Keel's fixed text with `happier session send` (see [budget](budget.md)).
6. **Notifications:** for a session that needs you, or one not run through Happier, the broker sends a push notification with `happier notify`.

One rule runs through all of them: **Happier's login never enters a sandbox** (next section).

### Without Happier

You lose the app, waking (a waiting session waits until you type `continue` in its terminal), push notifications, and the title and goal tools. Everything else works the same; Keel logs the Happier calls that fail and carries on.

### A new machine

1. Install Keel: `make install-cli`, `keel init`, `make keel-image`, `keel broker init && keel broker install`, `keel account add` (see [install](install.md)).
2. Install Happier and pair the machine: `happier setup`. For sessions started from the app, also its background service (`happier service`).
3. `keel happier install`, then restart the daemon, so restarted sessions stay in their sandbox.
4. Start sessions with a launch profile that sets `HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude`, or with `keel start --happier` on that machine.

A launch profile applies to every machine of the account: on a machine without Keel, a session with it fails with "executable not found".

### Not proven yet

- A clean install on a second machine, with or without Happier, and Happier on macOS.
- Whether a launch profile's own variables reach Claude when the app starts a session. A terminal-started Happier passes Claude only a few variables, which is why `keel start --happier` uses a launcher script.

## Why not Happier inside the sandbox

A machine paired with Happier holds a login for your whole Happier account. With it, a program can do anything the app can:

- start a session on any of your machines, the host included, in any folder and with any permission mode (`happier session create --machine-id …`);
- send messages to your other sessions, including ones that are not sandboxed;
- read the transcripts of all your sessions.

Happier trusts every paired machine equally. A sandbox that holds such a login has a way out of the sandbox. So Keel keeps Happier's login on the host, where it already is.

## Setting it up

1. `make install-cli` installs `keel` and the links `~/.local/bin/keel-claude`, `keel-cursor` and `keel-codex`.
2. In the Happier app, create a launch profile, for example "Claude (Keel sandbox)", with the environment variable:

   ```
   HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude
   ```

   Copy anything else your usual profile sets, such as `CLAUDE_CONFIG_DIR`.
3. Start a session with that profile. You choose per session whether it runs sandboxed.

From a terminal, `keel start --happier [--account <a>]` does the same without a profile: it starts `happier` in the project folder, in bypass mode like a plain `keel start`, with the kind `main`, also when started from a control session. The planning room then shows up in the Happier app, and Keel can wake it with a message when it waits for budget. With `--detached` it asks the Happier daemon to start the session and returns at once: the session has no terminal, and you use it in the Happier app only. Options after `--` go to `happier`. Happier started from a terminal passes Claude only a few variables of its environment (PATH, HOME, TERM and the like), so `--happier` points `HAPPIER_CLAUDE_PATH` at a small launcher script that sets `KEEL_ACCOUNT` and `KEEL_KIND` and runs `keel-claude`. The scripts are in `~/.local/state/keel/budget/happier-launch/`.

The profile applies to every machine of your Happier account. On a machine without Keel, sessions with it fail with "executable not found".

## What keel-claude does

`keel-claude` is `keel agent claude` under another name. For each start it:

- uses the sandbox of the session's folder, creating or starting it if needed. Happier starts several Claude processes at once (version check, a short test call, the session), so one start waits for another while the login is being attached;
- picks the account from `KEEL_ACCOUNT`, else the account whose config dir is `CLAUDE_CONFIG_DIR`, else the default account;
- leaves out `--debug-file`, which names a file on the host;
- passes a `--settings` file of the host (Happier writes one per session) to Claude as inline JSON, without its hooks, which would run host commands in the sandbox;
- replaces Happier's MCP server with an entry that goes through the broker (see below). Other MCP servers are left out, as they would run commands on the host;
- runs Claude as a child process, passes signals on, and ends with Claude's exit code;
- links Claude's transcripts into the host's projects folder (see below).

## Happier's MCP tools

Happier gives every session an MCP server with tools such as `change_title` and `action_execute`. `action_execute` is the entry to all Happier actions, including starting a session on another machine. In a sandbox, Claude reaches this server only through the broker:

- `keel-claude` registers a **route** on the host: a random ID tied to the sandbox and to the Happier session's MCP address. Claude gets the URL `/v1/mcp/<route>` and sends the sandbox's broker token. (Cursor cannot send it, see [Cursor](#cursor).)
- The broker forwards a route only for its own sandbox when a token is sent, and only to a loopback address, so a sandbox cannot use it to reach other ports on the host.
- `tools/list` shows only the allowed tools, and `tools/call` of any other tool is refused. Methods other than tools, ping and notifications are refused as well.
- Allowed by default: `change_title`, `session_goal_get`, `session_goal_set`, `session_goal_clear`. The broker config's `happier_mcp_tools` replaces this list.
- Every tool call is logged in the broker's log, allowed or refused.

## Transcripts and resume

When Claude has ended, for example after a crash, Happier resumes the session on the next message. It first checks that the transcript exists in the host's config dir. In a sandbox, Claude writes it to the agent home instead.

So while Claude runs, `keel-claude` links the agent home's transcripts into `<CLAUDE_CONFIG_DIR>/projects/` (default `~/.claude`). It uses **hard links to regular files only**. A symbolic link could be swapped by the agent for a link to any file on the host, which Happier would then read. A hard link always points at the file the agent wrote, and Claude only appends to it. Files already on the host are never replaced. `keel sessions` lists such a session once, under its sandbox.

### Restarts: keel happier install

Happier does not keep a session's environment or launch profile when it restarts a stopped session, for example when you write to it in the app: it starts its default Claude in the session's folder. For a sandbox session that was plain `claude` on the host, outside the sandbox and the budget, on whatever login `~/.claude` holds. Run once:

```
keel happier install
systemctl --user restart happier-daemon.default.service
```

`install` writes a systemd drop-in (`~/.config/systemd/user/happier-daemon.<name>.service.d/keel.conf`) that sets `HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude-auto` for the daemon. `keel-claude-auto` looks the session up by Happier's session ID: `keel-claude` records each session it runs (folder, account, kind, broker profile) in `~/.local/state/keel/budget/happier/<sandbox>/<id>`. A recorded session runs in its sandbox again, with the same settings. Every other session, and Happier's own calls without a session, run the host's `claude` unchanged. When a recorded session does not fit (another folder, a profile that does not give its sandbox), it fails with the reason instead of running on the host. A launch profile that sets `HAPPIER_CLAUDE_PATH` itself still decides for its sessions. `keel happier` shows whether the drop-in is there; `keel happier remove` deletes it.

## Cursor

For Cursor sessions, set in the launch profile:

```
HAPPIER_CURSOR_PATH=~/.local/bin/keel-cursor
```

`keel-cursor` is `keel agent cursor`. Happier talks to Cursor over ACP (JSON-RPC on stdin and stdout). For each start it:

- uses the folder's sandbox like `keel-claude`. The sandbox mounts the host's Cursor CLI (`~/.local/share/cursor-agent`) read-only, at the same path. Cursor cannot update itself inside: update it on the host. A sandbox created before Keel supported Cursor is created again by itself on the next start when no session runs in it; otherwise run `keel start --recreate`;
- logs in with the **host's Cursor login** (`~/.config/cursor/auth.json`) through the OpenShell provider `keel-agent-cursor`. The sandbox sees only a placeholder in `CURSOR_AUTH_TOKEN`; the proxy puts the token into requests of Cursor's `node` to Cursor's servers. When the host's login changes, Keel updates the provider on the next start;
- keeps Cursor's settings in the agent home (`CURSOR_CONFIG_DIR`) and turns on HTTP/1 for the agent connection (`network.useHttp1ForAgent`). Over HTTP/2 the proxy that adds the login fails the TLS handshake;
- answers Happier's `authenticate` itself. Cursor counts as logged in only when its stored token is an unexpired JWT, which the placeholder is not, so it would start a browser login. Its requests are logged in all the same;
- rewrites the MCP servers in `session/new` and `session/load`: Happier's server goes through the broker, others are left out, as for Claude. Cursor cannot send the sandbox's token in the header, so for requests without a token the route ID identifies the sandbox. It is random, made for one session and handed only to that sandbox;
- ends Cursor a few seconds after Happier closes its input: `cursor-agent acp` keeps running otherwise;
- when it cannot start Cursor (no login, a sandbox that needs recreating, a broker profile that does not exist), it stays and answers as an agent whose every reply is the reason. The app shows it instead of "Provider reported an error", and Happier does not start Cursor again and again.

Things to know:

- **No token budget.** Cursor does not report its usage locally, so Keel cannot count it.
- **The login is your whole Cursor account.** The agent cannot read the token, but it can use it through Cursor's servers, for example to start Cursor's cloud agents, which may have access to your GitHub repositories.
- Resume works through ACP (`session/load`), Cursor's chats stay in the sandbox.
- The access token of the host's login expires (Cursor's are valid for a few months). Using Cursor on the host refreshes it, and the next start passes the new one on.

## Codex

For Codex sessions, set in the launch profile:

```
HAPPIER_CODEX_APP_SERVER_BIN=~/.local/bin/keel-codex
```

Leave `HAPPIER_CODEX_TUI_BIN` unset. `keel-codex` is `keel agent codex`. For each start it:

- answers `--version` with the host's Codex, without starting the sandbox (Happier asks first);
- uses the folder's sandbox, which mounts the host's standalone Codex releases (`~/.codex/packages/standalone/releases`) read-only. Other installs of Codex (npm, Homebrew) are not supported. A sandbox created without it is created again by itself on the next start when no session runs in it;
- logs in with the **host's ChatGPT login** (`~/.codex/auth.json`, or `$CODEX_HOME`) through the OpenShell provider `keel-agent-codex`. The sandbox gets a placeholder in `KEEL_CODEX_TOKEN` (not `CODEX_ACCESS_TOKEN`, which Codex reads itself as something else), and the proxy adds the token to Codex's requests to `chatgpt.com` and `api.openai.com`;
- **refreshes the login on the host.** The access token lasts about ten days and the refresh token never enters the sandbox. When less than four days are left, Keel refreshes it with OpenAI and writes the new tokens back to `~/.codex/auth.json`, holding Codex's own lock (`auth.json.lock`) so Codex on the host and Keel do not both use the same refresh token. Running sessions get the new token as well: the proxy looks it up on every request;
- writes the sandbox's Codex home in the agent home (`CODEX_HOME`): a login with the placeholder, no refresh token and an id token without a valid signature, and a `config.toml` it does not touch again;
- rewrites `-c mcp_servers.*`: Happier's server goes through the broker (Codex sends the sandbox's token from `KEEL_HOST_TOKEN`), others are left out;
- for `app-server --listen unix://PATH`, which Happier uses, runs the app-server on a socket inside the sandbox and serves `PATH` on the host. Each connection goes through `codex app-server proxy` in the sandbox.

Things to know:

- **Codex's own sandbox does not work inside OpenShell.** Codex isolates commands with bubblewrap, which needs user namespaces, and OpenShell forbids them. In Happier's yolo mode Codex runs commands directly, confined by OpenShell. In the default mode each command fails in Codex's sandbox first, and Codex then asks "Do you want to allow running … outside the sandbox?"; approve it, OpenShell still confines the command. (Tested against the app-server; Happier shows such requests as approval prompts.)
- Codex first tries WebSockets, which the proxy does not pass on, and falls back to HTTPS by itself.
- **Token budget.** Keel mounts `/etc/codex` read-only into the sandbox, with managed requirements that run Keel's hook before every tool call, like Claude's. Codex reports in its transcript how much of its own 5-hour window the account has used; a session's use is how much that grew while it ran (other Codex use at the same time counts too). The session's limit is its kind's, as for Claude, and `keel budget status <session>` shows Codex sessions as well. Granting more works the same way.
- **Errors show in the app.** When `keel-codex` cannot start Codex, it still opens Happier's socket and answers every request with the reason, so the app shows it.
- **The login is your whole ChatGPT account.** Through `chatgpt.com` Codex also reaches ChatGPT's plugins and connectors.

## Herdr

- Happier runs its sessions in Herdr panes when configured to. That keeps working: the pane runs Happier on the host, and the agent is sandboxed.
- Never give a sandbox access to Herdr's socket (`~/.config/herdr/herdr.sock`). Whoever can talk to it can open a pane on the host and run any command there.
