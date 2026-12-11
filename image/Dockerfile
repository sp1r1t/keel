# Keel sandbox image: Debian slim, the agent CLI, general command-line tools and the small
# language runtimes (Node, Go, Python). The rule: a few hundred MB is fine, gigabytes are not.
# Large toolchains (Android SDK, JDK, Gradle, adb) stay on the host; reach them with "host".
FROM debian:trixie-slim

RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		bash ca-certificates curl git gnupg jq less make ripgrep fd-find tree file \
		unzip zip xz-utils libatomic1 procps openssh-client python3 python3-pip python3-venv vim-tiny diffutils patch \
	&& ln -s /usr/bin/fdfind /usr/local/bin/fd \
	&& install -d -m 0755 /etc/apt/keyrings \
	&& curl -fsSL https://downloads.claude.ai/keys/claude-code.asc -o /etc/apt/keyrings/claude-code.asc \
	&& test "$(gpg --show-keys --with-colons /etc/apt/keyrings/claude-code.asc | awk -F: '$1=="fpr"{print $10; exit}')" = 31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE \
	&& echo "deb [signed-by=/etc/apt/keyrings/claude-code.asc] https://downloads.claude.ai/claude-code/apt/stable stable main" > /etc/apt/sources.list.d/claude-code.list \
	&& apt-get update \
	&& apt-get install -y --no-install-recommends claude-code \
	&& apt-get clean && rm -rf /var/lib/apt/lists/*

# Node and Go from their official releases, pinned and checked (Debian's are older than what
# projects need). Update: change the version and the two checksums of each, from
# https://go.dev/dl/?mode=json and https://nodejs.org/dist/v<version>/SHASUMS256.txt
ARG TARGETARCH
ARG GO_VERSION=1.27.5
ARG GO_SHA256_amd64=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
ARG GO_SHA256_arm64=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
ARG NODE_VERSION=26.15.0
ARG NODE_SHA256_amd64=8cca2e7a67e8e7d21ba7929638b18c5ad1c77a3229c1105b687dd1522b7c3fc6
ARG NODE_SHA256_arm64=9e5b85bcf94d014fa1790a3215f9d72974ad5832fa9f9b9459fa01d415fd30af
RUN set -eux; \
	eval "go_sha=\$GO_SHA256_${TARGETARCH}"; eval "node_sha=\$NODE_SHA256_${TARGETARCH}"; \
	case "$TARGETARCH" in amd64) node_arch=x64 ;; arm64) node_arch=arm64 ;; *) echo "unsupported arch $TARGETARCH"; exit 1 ;; esac; \
	curl -fsSL -o /tmp/go.tgz "https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz"; \
	echo "$go_sha  /tmp/go.tgz" | sha256sum -c -; \
	tar -C /usr/local -xzf /tmp/go.tgz; \
	ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/; \
	curl -fsSL -o /tmp/node.txz "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz"; \
	echo "$node_sha  /tmp/node.txz" | sha256sum -c -; \
	tar -C /usr/local --strip-components=1 --exclude='*/CHANGELOG.md' --exclude='*/README.md' --exclude='*/LICENSE' -xJf /tmp/node.txz; \
	rm -f /tmp/go.tgz /tmp/node.txz
# openshell exec ignores ENV PATH, so go and gofmt are also linked into /usr/local/bin above.
ENV PATH=/usr/local/go/bin:$PATH

# The code health check (host complexity, see design/quality-checks.md): clang-tidy measures the
# cognitive complexity of C and C++, lizard (pinned) lines, parameters and nesting in about twenty
# languages. Go is measured inside host and needs neither.
ARG LIZARD_VERSION=1.26.1
RUN apt-get update \
	&& apt-get install -y --no-install-recommends clang-tidy \
	&& apt-get clean && rm -rf /var/lib/apt/lists/* \
	&& python3 -m venv /opt/lizard \
	&& /opt/lizard/bin/pip install --no-cache-dir "lizard==${LIZARD_VERSION}" \
	&& ln -s /opt/lizard/bin/lizard /usr/local/bin/lizard

ARG AGENT_UID=1000
ARG AGENT_GID=1000
RUN groupadd --non-unique --gid "$AGENT_GID" agent \
	&& useradd --non-unique --uid "$AGENT_UID" --gid "$AGENT_GID" --create-home --home-dir /sandbox --shell /bin/bash agent \
	&& git config --system user.name agent && git config --system user.email agent@localhost \
	&& install -d -m 0755 /etc/claude-code

# The host client: the only program the network policy lets reach the broker.
COPY host-linux-${TARGETARCH} /usr/local/bin/host
# keel-plan: the plan checker, so an agent that writes a plan can validate it (keel is not here).
COPY keel-plan-linux-${TARGETARCH} /usr/local/bin/keel-plan

WORKDIR /sandbox
USER ${AGENT_UID}:${AGENT_GID}
