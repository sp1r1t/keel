# agent-sandbox

Claude Code in an OpenShell sandbox: our image provides the tools, `policies/` says what is allowed, OpenShell enforces it.

## Use

    ./claude-sandbox ~/path/to/project

The folder is mounted into the sandbox at the same path as on the host, and the agent edits it directly. Nothing else of the host is there. Linked git worktrees work: the shared git data is mounted too.

Read-only inside the sandbox: `.claude/`, `.cursor/`, `.codex/` (created empty if absent), git hooks, git config, the git data of other worktrees and submodules, and `.git` pointer files.

The agent can change everything else, including build scripts such as `gradlew`, which run with your rights if you run them on the host. In a git project it can also change any branch.

The first run for a folder creates a sandbox, later runs reuse it. Log in once per sandbox with `/login`. Mounts are fixed at creation; delete the sandbox to change them.

    openshell sandbox list
    openshell sandbox delete <name>
    openshell logs <name>
    openshell rule get <name> --status pending

Deleting a sandbox deletes its login and Claude history. Your folder stays.

## Android

    ./claude-sandbox --android ~/path/to/android-project

Uses `Dockerfile.android` (JDK 17, SDK 36, NDK 28.2, CMake 3.22.1; no emulator) and `policies/android.yaml`, which adds read-only access to the Gradle, Google and Maven download servers. Device and emulator tests stay on the host.

The first build downloads about 2 GB into the sandbox. OpenShell allows 96 simultaneous connections per sandbox; a cold build can exceed that and fail with `Connection timed out`. Run it again, downloads are kept.

Build output goes into the mounted folder. Do not build the same folder on the host and in the sandbox at once.

## Maintain

    make image            rebuild the base image
    make android-image    rebuild the Android image
    make test     check isolation and mounting in fresh sandboxes

## Set up a machine

Needs Docker 28+, Linux 6.2+ with Landlock, and OpenShell with its Docker driver.

Arch: install `openshell-bin` from the AUR, then put `openshell-driver-docker` from the matching GitHub release (verify its checksum) in `~/.local/libexec/openshell/`. Then:

    echo OPENSHELL_TELEMETRY_ENABLED=false > ~/.config/openshell/gateway.env
    cp gateway.toml ~/.config/openshell/gateway.toml
    systemctl --user enable --now openshell-gateway
    openshell gateway add https://127.0.0.1:17670 --local --name openshell
    make image test

Debian, Ubuntu and Fedora: use the official OpenShell installer.
