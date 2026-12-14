---
title: Host broker
summary: How sandboxes run Gradle, adb, device and nmap on the host, and the rules for each
order: 9
commands: [keel broker init, keel broker install, keel broker status, keel broker add, keel broker check, host]
related: [sandboxes, security, files]
---

## Why a broker

Some tools can't usefully run inside a sandbox:

- **Android SDK, Gradle and JDKs** are several gigabytes, already installed on the host, and builds reuse the host's caches.
- **Devices and emulators** (`adb`, `device`) are attached to the host.
- **`nmap`** needs the host's network: a sandbox's traffic only leaves through OpenShell's proxy, to allowed hosts. Through the broker, scans reach only the ranges you allow.

Instead, a sandbox asks the broker, a service on the host, to run a command for it. The broker checks the command against the sandbox's profile and the tool's rules, runs it, and returns the result.

Network access is a separate matter: the Claude API and other hosts are allowed or refused by OpenShell's policy, not by the broker.

## Using it from a sandbox

```
host gradle :app:assembleDebug
host device claim emulator
host adb -s emulator-5554 shell getprop ro.build.version.release
host device install emulator-5554 app/build/outputs/apk/debug/app-debug.apk
host device release --all
```

- The `host` client sends the command words, the working folder and the sandbox's token.
- It prints progress, then the exit code and the last 40 lines (`host --tail N` for more or fewer).
- The full output goes to `.keel/logs/` in the project.
- A refused command says why, for example that a tool is not in the profile, or that the broker has no support for it at all.

## Supported tools and their rules

Only five tools exist. Each has its own validator in the broker's code; adding a name to a profile cannot enable a new tool.

- **gradle**: runs the project's `./gradlew`, otherwise the configured Gradle. Options that point Gradle at files outside the project (init scripts, another settings file, another Gradle home) are refused. One build per project at a time; a second one waits.
- **adb**: needs `-s <serial>` of a device the sandbox has claimed. `install`, `root`, `remount` and options that change the adb server are refused; installs go through `device install`.
- **device**: `claim`, `release`, `install`, `status`. The holder (`--as`) is always the sandbox's name, so a sandbox cannot act for another.
- **nmap**: targets must be IP addresses or ranges inside the profile's allowed ranges; only the profile's scan types; no scripts, no target files.
- **serve**: `start`, `stop`, `list`. Lets you open a web server the agent runs in the sandbox; see [Opening a sandbox's web server](#opening-a-sandboxs-web-server).

For every tool:

- no shell: the command runs exactly as given, with a clean environment (`PATH`, `HOME` and what the config lists, such as `JAVA_HOME`);
- the working folder and every file argument must be inside the sandbox's mounts, and files it writes inside a read-write mount; symlinks are resolved first;
- a time limit per tool, after which the whole process group is stopped; a command also stops when the client goes away.

## Profiles

A broker profile lists the tools a sandbox may use. `keel broker init` writes two:

- `android`: `gradle`, `adb`, `device`, and `serve` when `openshell` is found. The default for `keel start`.
- `recon`: `nmap`, with allowed target ranges (your local network) and scan types (`-sn`, `-sT`, `-sV`).

`keel start --profile recon` starts a folder's sandbox with that profile.

## Opening a sandbox's web server

A sandbox can't be reached from outside, so a page or dev server the agent starts there can't be opened directly. `host serve` makes that possible:

```
host serve start      # prints the port to serve on and the link
python3 -m http.server 8801 --bind 127.0.0.1
host serve list       # this sandbox's forward
host serve stop
```

- The broker claims a host port, through `device port claim` under `<sandbox>-serve` if the device script exists, otherwise the first free one of `tools.serve.ports` (default `8800-8899`).
- It runs `openshell forward start` from that host port to the same port on the sandbox's loopback. The agent starts its server on `127.0.0.1:<port>` and gives you the link.
- The host side binds to loopback. With `"serve_lan": true` in the profile it binds to the host's LAN address (or `tools.serve.bind`), so a phone on the same network can open the link.
- One forward per sandbox. It ends after the tool's time limit (`timeout_min`, 72 hours by default), on `host serve stop`, on `keel stop` or `keel delete`, and when the sandbox is removed from the registry.
- Nothing from the project runs on the host, and the forward only carries requests in: the sandbox still can't open connections.
- The forwards are kept in `serves.json` next to the registry. Every five minutes the broker ends the expired ones and starts again those that died. A broker restart ends them all, since they run in its service.
- `keel broker status` lists the current forwards under `serving:`.

Example config:

```json
"tools":    { "serve": { "path": "openshell", "timeout_min": 4320 } },
"profiles": { "android": { "tools": ["gradle", "adb", "device", "serve"], "serve_lan": true } }
```

## Running the broker

- `keel broker init` writes `{{config}}/broker.json` from the tools it finds. `--print` shows it without writing; `--force` replaces an existing one.
- `keel broker install` runs it as a user service (systemd on Linux, launchd on macOS), now and at every login. Run it again after rebuilding `keel`. `keel broker uninstall` removes the service and keeps the config.
- `keel broker status` shows the service, the process, whether the address answers, the profiles, the registered sandboxes and the last log lines. It warns when `keel` was rebuilt after the broker started. It exits 3 when the broker is not up.
- Logs: `journalctl --user -u keel-broker` on Linux, `~/Library/Logs/keel-broker.log` on macOS.
- Config and registry are read on every request; changes need no restart.

## How sandboxes reach it

- The broker listens on `127.0.0.1:7777` only and refuses any other address, so it is never reachable from your network.
- Sandboxes reach it at `host.openshell.internal`, which OpenShell maps to the host, loopback included, with containers on Linux and with VMs on macOS.
- The sandbox policy lets only the `host` program reach only the broker's port. curl and other programs are refused, also when they try to bypass the proxy.

## Tokens and registration

- `keel start` registers each sandbox: `keel broker add <sandbox> --profile <p> --mount <path>` prints a token, which reaches the sandbox as `KEEL_HOST_TOKEN`.
- The broker stores only a hash of the token, in `{{state}}/broker/sandboxes.json`.
- The token identifies the sandbox, and with it its profile, kind and mounts.
- `keel broker check <sandbox> -- <tool> <args>` shows what a command would run, or why it is refused, without running it.
- `keel delete` removes the registration.

## Known gap

Build scripts (`build.gradle`, `gradlew` itself) run on the host with your rights, and the agent can edit them. Review such changes before building. Running host builds inside a host-side sandbox is planned.
