---
title: Happier and other programs
summary: Steer sandboxed Claude and Cursor sessions from the Happier app; why Happier stays on the host
order: 9
commands: [keel agent claude, keel-claude, keel agent cursor, keel-cursor]
related: [sandboxes, broker, security, accounts]
---

## The idea

[Happier](https://happier.dev) lets you steer coding agents from your phone: messages, images, voice. Its CLI runs on the machine, starts the agent as a subprocess and relays everything to the Happier server and the app.

With Keel, **Happier stays on the host and only the agent runs in the sandbox.** Happier starts Claude through `keel-claude` instead of `claude`, and `keel-claude` runs Claude in the folder's sandbox. Happier talks to Claude over stdin and stdout as usual, so the app works the same.

## Why not Happier inside the sandbox

A machine paired with Happier holds a login for your whole Happier account. With it, a program can do anything the app can:

- start a session on any of your machines, the host included, in any folder and with any permission mode (`happier session create --machine-id …`);
- send messages to your other sessions, including ones that are not sandboxed;
- read the transcripts of all your sessions.

Happier trusts every paired machine equally. A sandbox that holds such a login has a way out of the sandbox. So Keel keeps Happier's login on the host, where it already is.

## Setting it up

1. `make install-cli` installs `keel` and the links `~/.local/bin/keel-claude` and `~/.local/bin/keel-cursor`.
2. In the Happier app, create a launch profile, for example "Claude (Keel sandbox)", with the environment variable:

   ```
   HAPPIER_CLAUDE_PATH=~/.local/bin/keel-claude
   ```

   Copy anything else your usual profile sets, such as `CLAUDE_CONFIG_DIR`.
3. Start a session with that profile. You choose per session whether it runs sandboxed.

The profile applies to every machine of your Happier account. On a machine without Keel, sessions with it fail with "executable not found".

## What keel-claude does

`keel-claude` is `keel agent claude` under another name. For each start it:

- uses the sandbox of the session's folder, creating or starting it if needed. Happier starts several Claude processes at once (version check, a short test call, the session), so one start waits for another while the login is being attached;
- picks the account from `KEEL_ACCOUNT`, else the account whose config dir is `CLAUDE_CONFIG_DIR`, else the default account;
- leaves out `--debug-file`, which names a file on the host;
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

## Cursor

For Cursor sessions, set in the launch profile:

```
HAPPIER_CURSOR_PATH=~/.local/bin/keel-cursor
```

`keel-cursor` is `keel agent cursor`. Happier talks to Cursor over ACP (JSON-RPC on stdin and stdout). For each start it:

- uses the folder's sandbox like `keel-claude`. The sandbox mounts the host's Cursor CLI (`~/.local/share/cursor-agent`) read-only, at the same path. Cursor cannot update itself inside: update it on the host. Sandboxes created before Keel supported Cursor need `keel start --recreate` once; `keel-cursor` says so;
- logs in with the **host's Cursor login** (`~/.config/cursor/auth.json`) through the OpenShell provider `keel-agent-cursor`. The sandbox sees only a placeholder in `CURSOR_AUTH_TOKEN`; the proxy puts the token into requests of Cursor's `node` to Cursor's servers. When the host's login changes, Keel updates the provider on the next start;
- keeps Cursor's settings in the agent home (`CURSOR_CONFIG_DIR`) and turns on HTTP/1 for the agent connection (`network.useHttp1ForAgent`). Over HTTP/2 the proxy that adds the login fails the TLS handshake;
- answers Happier's `authenticate` itself. Cursor counts as logged in only when its stored token is an unexpired JWT, which the placeholder is not, so it would start a browser login. Its requests are logged in all the same;
- rewrites the MCP servers in `session/new` and `session/load`: Happier's server goes through the broker, others are left out, as for Claude. Cursor cannot send the sandbox's token in the header, so for requests without a token the route ID identifies the sandbox. It is random, made for one session and handed only to that sandbox;
- ends Cursor a few seconds after Happier closes its input: `cursor-agent acp` keeps running otherwise.

Things to know:

- **No token budget.** The budget counts Claude's sessions only.
- **The login is your whole Cursor account.** The agent cannot read the token, but it can use it through Cursor's servers, for example to start Cursor's cloud agents, which may have access to your GitHub repositories.
- Resume works through ACP (`session/load`), Cursor's chats stay in the sandbox.
- The access token of the host's login expires (Cursor's are valid for a few months). Using Cursor on the host refreshes it, and the next start passes the new one on.

## Codex and Herdr

- Happier has similar settings for Codex (`HAPPIER_CODEX_*_BIN`). Keel does not support Codex yet.
- Happier runs its sessions in Herdr panes when configured to. That keeps working: the pane runs Happier on the host, and Claude in it is sandboxed.
- Never give a sandbox access to Herdr's socket (`~/.config/herdr/herdr.sock`). Whoever can talk to it can open a pane on the host and run any command there.
