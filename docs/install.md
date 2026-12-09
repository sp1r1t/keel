---
title: Installing Keel
summary: Requirements and the setup steps on a new machine, in order
order: 4
commands: [make install-cli, keel init, make keel-image, keel broker init, keel broker install, keel account add, keel autocomplete]
related: [budget, broker, accounts, files]
---

## Requirements

- **Linux:** a kernel with Landlock (6.2 or later) and the OpenShell gateway with a container driver. Podman is the intended engine; Docker works too.
- **macOS:** Apple Silicon, OpenShell from its Homebrew formula with the VM driver. Intel Macs are not supported by OpenShell.
- **To build:** Go. **For the web version of these pages:** pandoc.

## 1. Build and install `keel`

```
cd ~/projects/keel
make install-cli
```

This puts `keel` into `~/.local/bin`. Rebuild the same way after pulling changes; a running broker picks up the new binary with `keel broker install`.

## 2. Budget configuration

The budget reads `{{config}}/budget.json`: the window length, the kinds, a calibration per account and the model prices. See [budget](budget.md) for the format. Without a calibration for an account, its sessions are counted but not limited.

## 3. Budget hooks for sessions on the host

To limit your normal Claude Code sessions too, add three hooks to the `settings.json` of each Claude config folder (`~/.claude`, `~/.claude-work`, ...): `PreToolUse` with matcher `""`, `SubagentStart` and `SubagentStop`, each running `keel budget hook`. They apply from each session's next tool call.

## 4. Agent homes and image

```
keel init
make keel-image
```

- `keel init` creates the shared part of the sandbox agent home: managed settings with the budget hooks, and a `CLAUDE.md` for sandboxed agents. Run it again after updating Keel. See [agent homes](agent-homes.md).
- `make keel-image` builds the sandbox image `keel:latest` (Debian slim with Claude Code, git, ripgrep, fd, jq, Node, Go, Python and the `host` client).

## 5. Broker

```
keel broker init
keel broker install
keel broker status
```

- `init` writes the broker config from the tools it finds: Java, the Android SDK, Gradle, `nmap`, the `device` script, and your local network for `nmap`. It lists what it could not find.
- `install` runs the broker as a user service (systemd on Linux, launchd on macOS), now and at every login.
- `status` should end with "answers". See [broker](broker.md).

## 6. Accounts

```
keel account add
```

It asks for a name, the provider (`anthropic`) and the account's Claude config folder, then offers to log in: `claude setup-token` runs in your terminal, you log in in the browser, and Keel stores the token. Repeat for each account. See [accounts](accounts.md).

## 7. Shell completion

```
keel autocomplete
```

installs the completion for your shell (from `$SHELL`; or name one: `keel autocomplete zsh`). For zsh it writes `~/.zsh/completions/_keel`, or updates the `_keel` you already have in `~/.zfunc` or `~/.local/share/zsh/site-functions`; that folder must be in your `$fpath`. For bash it writes `~/.local/share/bash-completion/completions/keel`. Run it again after every new `keel`: it says whether the completion was installed, updated or already up to date. Open shells keep the old one until you start a new shell, or in zsh run `unfunction _keel; autoload -Uz _keel`.

Session IDs, accounts, topics of `keel docs` and the rules of `keel regulate remove` complete with descriptions. `keel completion zsh|bash` prints the script instead, if you want to put it somewhere yourself.

## 8. First sandbox

```
cd ~/projects/some-project
keel start
```

The first start creates the sandbox (about half a minute); later starts reconnect in seconds.

## These pages as a website

```
make docs
```

writes HTML pages into `docs/site/`, with your machine's paths filled in. Serve that folder with any static web server.
