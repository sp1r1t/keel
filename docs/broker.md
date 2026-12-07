---
title: Host broker
summary: How sandboxes run Gradle, adb, device and nmap on the host, and the rules for each
order: 8
commands: [keel broker init, keel broker install, keel broker status, keel broker add, keel broker check, host]
related: [sandboxes, security, files]
---

## Why a broker

Some tools can't usefully run inside a sandbox:

- **Android SDK, Gradle and JDKs** are several gigabytes, already installed on the host, and builds reuse the host's caches.
- **Devices and emulators** (`adb`, `device`) are attached to the host.
- **`nmap`** is small, but a sandbox has no direct network access: its traffic only leaves through OpenShell's proxy, and only to allowed hosts. A scan needs the host's network, and it should only reach the ranges you allow.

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

Only four tools exist. Each has its own validator in the broker's code; adding a name to a profile cannot enable a new tool.

- **gradle**: runs the project's `./gradlew`, otherwise the configured Gradle. Options that point Gradle at files outside the project (init scripts, another settings file, another Gradle home) are refused. One build per project at a time; a second one waits.
- **adb**: needs `-s <serial>` of a device the sandbox has claimed. `install`, `root`, `remount` and options that change the adb server are refused; installs go through `device install`.
- **device**: `claim`, `release`, `install`, `status`. The holder (`--as`) is always the sandbox's name, so a sandbox cannot act for another.
- **nmap**: targets must be IP addresses or ranges inside the profile's allowed ranges; only the profile's scan types; no scripts, no target files.

For every tool:

- no shell: the command runs exactly as given, with a clean environment (`PATH`, `HOME` and what the config lists, such as `JAVA_HOME`);
- the working folder and every file argument must be inside the sandbox's mounts, and files it writes inside a read-write mount; symlinks are resolved first;
- a time limit per tool, after which the whole process group is stopped; a command also stops when the client goes away.

## Profiles

A broker profile lists the tools a sandbox may use. `keel broker init` writes two:

- `android`: `gradle`, `adb`, `device`. The default for `keel start`.
- `recon`: `nmap`, with allowed target ranges (your local network) and scan types (`-sn`, `-sT`, `-sV`).

`keel start --profile recon` starts a folder's sandbox with that profile.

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
