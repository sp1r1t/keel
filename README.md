<p align="center"><img src="assets/logo.png" alt="Keel" width="160"></p>

# Keel

**Ship better software.**

Keel runs coding agents in sandboxes and keeps them within limits you set: a token budget per session, logins the agent cannot read, only its own project folder, only the Claude API on the network, and host tools (Gradle, `adb`, `nmap`) only through a broker that checks every command. Claude Code is fully supported. Codex and Cursor run in the sandbox too (`keel agent codex`, `keel agent cursor`), so far without the regulator, the quality checks and the factory's workers. Keel is built on [OpenShell](https://github.com/ai-openshell/openshell).

Keel has two layers. The sandbox is layer 1: hard limits that do not depend on the agent's cooperation. The **factory** is layer 2: a planning room where you and an agent write a plan, and a factory floor where `keel run` turns the plan into code with worker agents, gates between the stations and a check at the end, leaving a branch for you to review. See `keel docs layers` and `keel docs orchestrator`.

Quality checks run after every edit an agent makes and again at every gate: formatting, and the quality capabilities a project switches on, such as cognitive complexity, duplicated code and dead code, in Go, TypeScript and JavaScript, Python and Kotlin. They judge only what the agent changed, and a check that cannot run never counts as passed. See `keel docs checks` and `keel docs quality`.

## Quick start

    make install-cli      # keel into ~/.local/bin
    keel init
    make keel-image
    keel broker init && keel broker install
    keel account add
    cd ~/projects/some-project && keel start

The full steps, with requirements, are in `docs/install.md`.

## Documentation

The pages in [`docs/`](docs/) are built into `keel`:

    keel docs                 list the topics
    keel docs <topic>         read one (any unique prefix: keel docs acc)
    keel docs search <words>  search all of them

`make docs` renders the same pages as a website into `docs/site/` (needs pandoc), with your machine's paths filled in.

Start with `keel docs overview`, then `keel docs concepts`. `keel docs security` describes what Keel protects against and its known gaps.

## Repository

- `cli/`: the `keel` command; `cli/host/`: the `host` client used inside sandboxes.
- `plan/`: plans and their checker (`keel-plan`); `boundary/`: the file boundary of a worker.
- `checks/`: the quality checks runner; `quality/`: the table of quality capabilities; `complexity/`, `duplication/`, `deadcode/`: the capabilities, one adapter per language.
- `docs/`: the documentation; `docs/web/`: the website template.
- `image/`: the sandbox image `keel:latest`.
- `tests/`: end-to-end tests that need OpenShell; `go test ./...` for the rest.
- `DESIGN.md`, `design/`: design notes.

## The earlier prototype

`claude-sandbox`, `Dockerfile`, `Dockerfile.android`, `policies/` and `make image|android-image|test` are the prototype Keel grew out of: Claude Code in an OpenShell sandbox, with the Android toolchain inside the image. They still work but are superseded by `keel start` and the broker.

## OpenShell on Arch Linux

Install `openshell-bin` from the AUR, then put the container driver from the matching GitHub release (verify its checksum) in `~/.local/libexec/openshell/`. Then:

    echo OPENSHELL_TELEMETRY_ENABLED=false > ~/.config/openshell/gateway.env
    cp gateway.toml ~/.config/openshell/gateway.toml
    systemctl --user enable --now openshell-gateway
    openshell gateway add https://127.0.0.1:17670 --local --name openshell

Debian, Ubuntu and Fedora: use the official OpenShell installer.

## Committing

Commit with `scripts/commit`; `scripts/commit --help` lists the steps every commit goes through.

## License

Copyright 2026 Julian Konrath. Licensed under the [Apache License, Version 2.0](LICENSE).
