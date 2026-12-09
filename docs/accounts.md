---
title: Accounts and logins
summary: Accounts, how logging in works, and how the token is kept away from the agent
order: 7
commands: [keel accounts, keel account add, keel account default, keel account remove, keel login, keel start --account, keel resume --account]
related: [budget, security, sandboxes]
---

## Accounts

A Keel account is one login of a provider, under a name you choose, for example `7bit`, `work` or `personal`.

- `keel account add` adds one. It asks for every value you leave out, with Tab completion of folders and names:
  - a name: lowercase letters, digits and dashes;
  - the provider: only `anthropic` (a Claude subscription) exists so far; the provider is stored with each account, so others can be added later;
  - the account's Claude config folder on the host, for example `~/.claude-work`. It links the account to its budget calibration.
- `keel accounts` lists them: default marker, provider, config folder, whether it is logged in and since when, and its usage in the window.
- `keel account default <name>` changes the default. The first account added becomes it.
- `keel account remove <name>` removes an account, its stored token and its OpenShell provider.

## Choosing an account per session

- Every session runs with one account: `keel start --account <name>`, `keel resume --account <name>`, or the default without the option.
- The account belongs to the session, not to the sandbox. The same sandbox can run a `7bit` session now and a `work` session later, without being recreated.
- Inside the sandbox, `KEEL_ACCOUNT` names the session's account. The broker uses it to price the session with that account's calibration (see [budget](budget.md)).
- Switching a sandbox to another account ends the login of sessions still running there with the old one; Keel warns when it does this.

## Logging in

`keel login [<account>]`, or "Log in now?" in `keel account add`:

1. Keel runs `claude setup-token` in your terminal, with the account's config folder set.
2. You log in in the browser. The browser decides which account the token is for, so log in as the account you mean.
3. `setup-token` shows a long-lived token (valid for a year). Keel runs it under `script`, which records the terminal; it finds the token in the recording, stores it, and deletes the recording at once.
4. If no token is found (cancelled, or a changed output), Keel asks you to paste one.

Why a separate token instead of your normal login: the normal login in `~/.claude*/.credentials.json` holds a refresh token that Claude Code replaces now and then. If the host and several sandboxes refreshed the same login, they would overwrite each other and log one another out. A `setup-token` token never refreshes, and you can revoke it without logging out on the host.

After about a year the token expires: run `keel login <account>` again.

## How the token is kept from the agent

The agent in a sandbox can use the login, through Claude Code, but cannot read it.

- Keel stores the token on the host (`{{config}}/tokens/<account>`, readable only by you) and in OpenShell's gateway, as a **provider** named `keel-<account>`.
- The provider uses Keel's own OpenShell provider profile, `keel-claude`, which Keel imports into the gateway on first use. It says:
  - the credential is `CLAUDE_CODE_OAUTH_TOKEN`;
  - it is sent as a bearer token in the `Authorization` header;
  - only to `api.anthropic.com`, `platform.claude.com` and `claude.ai`, port 443;
  - only from the program `/usr/bin/claude`.
- `keel start` attaches the session's provider to the sandbox and detaches other Keel logins.
- Inside the sandbox, `CLAUDE_CODE_OAUTH_TOKEN` holds only a placeholder, such as `openshell:resolve:env:v720…_CLAUDE_CODE_OAUTH_TOKEN`.
- All traffic leaves the sandbox through OpenShell's proxy, which reads Claude Code's requests to Anthropic (the policy inspects them as HTTP). There it replaces the placeholder with the real token, and only there.
- The placeholder is useless anywhere else: sent to another host, in another header, or by another program, it is refused (HTTP 403, `credential_endpoint_mismatch`) and never resolved.
- The token reaches `openshell` through the environment of the command that stores it, never as a command-line argument, so it does not show in the process list.
- `tests/start-e2e.sh` checks that the sandbox sees a placeholder and that the token is nowhere in the sandbox's files.

What this does not cover:

- The agent can still use the login through Claude Code itself, within the session's budget.
- `KEEL_ACCOUNT` is visible and changeable: an agent could name another configured account to the broker and be counted with that account's calibration.

## Other providers

Only `anthropic` is built. A new provider needs its own login flow, its own OpenShell provider profile and its own budget calibration; the account store already records each account's provider.
