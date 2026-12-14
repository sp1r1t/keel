.PHONY: image android-image test

image:
	docker build --pull --build-arg AGENT_UID=$$(id -u) --build-arg AGENT_GID=$$(id -g) -t agent-sandbox:latest .

android-image: image
	docker build --build-arg AGENT_UID=$$(id -u) --build-arg AGENT_GID=$$(id -g) --build-arg HOST_SDK_DIR=$$HOME/Android/Sdk -f Dockerfile.android -t agent-sandbox-android:latest .

test:
	tests/mounts.sh
	openshell sandbox create --name isolation-test --from agent-sandbox:latest --policy policies/claude.yaml --no-auto-providers --detach -- sleep infinity
	openshell sandbox exec --name isolation-test -- bash -c "$$(cat tests/inside.sh)"; rc=$$?; openshell sandbox delete isolation-test; exit $$rc

# ---- Keel ----
.PHONY: keel-image install-cli docs
ARCH := $(shell uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
export GOTMPDIR ?= $(HOME)/.cache/gotmp

install-cli:
	mkdir -p $(GOTMPDIR)
	go build -o $(HOME)/.local/bin/keel ./cli
	@# keel-claude, keel-cursor, keel-codex: the agent in the sandbox for programs such as
	@# Happier (HAPPIER_CLAUDE_PATH, HAPPIER_CURSOR_PATH, HAPPIER_CODEX_APP_SERVER_BIN).
	ln -sf keel $(HOME)/.local/bin/keel-claude
	@# keel-claude-auto: the Happier daemon's default Claude after keel happier install.
	ln -sf keel $(HOME)/.local/bin/keel-claude-auto
	ln -sf keel $(HOME)/.local/bin/keel-cursor
	ln -sf keel $(HOME)/.local/bin/keel-codex
	@# Keep an installed zsh completion in step with the new binary.
	@if [ -f $(HOME)/.zsh/completions/_keel ]; then $(HOME)/.local/bin/keel completion zsh > $(HOME)/.zsh/completions/_keel && echo "updated ~/.zsh/completions/_keel"; fi

keel-image:
	mkdir -p $(GOTMPDIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) go build -o image/host-linux-$(ARCH) ./cli/host
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) go build -o image/keel-plan-linux-$(ARCH) ./plan/keel-plan
	docker build --pull --build-arg TARGETARCH=$(ARCH) --build-arg AGENT_UID=$$(id -u) --build-arg AGENT_GID=$$(id -g) -t keel:latest image

docs:
	mkdir -p $(GOTMPDIR)
	go build -o $(GOTMPDIR)/keel-docs ./cli
	docs/web/build.sh $(GOTMPDIR)/keel-docs docs/site
