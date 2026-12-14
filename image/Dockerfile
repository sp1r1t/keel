# Keel sandbox image: Debian slim, the agent CLI, general command-line tools and the small
# language runtimes (Node, Go, Python), plus a Java runtime for the Kotlin quality tools. The rule:
# anything added that is over 10 MB installed needs the user's approval first.
# Large toolchains (Android SDK, Gradle, adb) stay on the host; reach them with "host".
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

# The code health check (host complexity, see design/quality-checks.md): lizard, pinned, measures
# cognitive complexity, lines, parameters and nesting in about twenty languages; Go is measured
# inside host. Installed under /usr/local/lib, which the sandbox may read (not /opt). No venv,
# 12 MB: lizard 1.26 imports pygments at start, so it cannot be left out.
ARG LIZARD_VERSION=1.26.1
ARG PATHSPEC_VERSION=1.1.1
ARG PYGMENTS_VERSION=2.19.2
RUN pip3 install --no-deps --no-cache-dir --break-system-packages --target /usr/local/lib/lizard \
		"lizard==${LIZARD_VERSION}" "pathspec==${PATHSPEC_VERSION}" "pygments==${PYGMENTS_VERSION}" \
	&& printf '#!/bin/sh\nexec python3 -I -c "import sys; sys.path.insert(0, \\"/usr/local/lib/lizard\\"); sys.argv[0] = \\"lizard\\"; import lizard; sys.exit(lizard.main())" "$@"\n' > /usr/local/bin/lizard \
	&& chmod 0755 /usr/local/bin/lizard

# The dead code capability for Python (host deadcode, see design/capabilities.md): vulture, MIT,
# pinned, 0.4 MB, no dependencies on Python 3.11 and later. Installed like lizard.
ARG VULTURE_VERSION=2.16
RUN pip3 install --no-deps --no-cache-dir --break-system-packages --target /usr/local/lib/vulture \
		"vulture==${VULTURE_VERSION}" \
	&& printf '#!/bin/sh\nexec python3 -I -c "import sys; sys.path.insert(0, \\"/usr/local/lib/vulture\\"); sys.argv[0] = \\"vulture\\"; import vulture.core; sys.exit(vulture.core.main())" "$@"\n' > /usr/local/bin/vulture \
	&& chmod 0755 /usr/local/bin/vulture \
	&& vulture --version

# The duplication capability (host duplication, see design/capabilities.md): jscpd 5, MIT, one native
# program of 47 MB (approved 2026-12-14), from its npm platform package, pinned by checksum. It
# needs no Node at run time.
ARG JSCPD_VERSION=5.4.3
ARG JSCPD_SHA256_amd64=d1848a5cea3695272911239398bf7a2986d171272c67e806db9d3e60e55c9565
ARG JSCPD_SHA256_arm64=2b8b64332e37cda62818d652fed602652c26f9ec5c2e833ddfa19752200f9262
RUN set -eux; \
	eval "sha=\$JSCPD_SHA256_${TARGETARCH}"; \
	case "$TARGETARCH" in amd64) arch=x64 ;; arm64) arch=arm64 ;; *) echo "unsupported arch $TARGETARCH"; exit 1 ;; esac; \
	curl -fsSL -o /tmp/jscpd.tgz "https://registry.npmjs.org/jscpd-linux-${arch}-gnu/-/jscpd-linux-${arch}-gnu-${JSCPD_VERSION}.tgz"; \
	echo "$sha  /tmp/jscpd.tgz" | sha256sum -c -; \
	tar -xzf /tmp/jscpd.tgz -C /usr/local/bin --strip-components=2 package/bin/jscpd; \
	chmod 0755 /usr/local/bin/jscpd; \
	rm -f /tmp/jscpd.tgz; \
	jscpd --version

# Dead code for TypeScript and JavaScript (host deadcode): knip, ISC, 27 MB (approved 2026-12-15),
# pinned with its dependencies by image/knip/package-lock.json. Update: change the version in
# image/knip/package.json and run npm install --package-lock-only there.
COPY knip/ /usr/local/lib/knip/
RUN cd /usr/local/lib/knip \
	&& npm ci --omit=dev --no-audit --no-fund --cache /tmp/npm-cache \
	&& rm -rf /tmp/npm-cache \
	&& ln -s /usr/local/lib/knip/node_modules/.bin/knip /usr/local/bin/knip \
	&& knip --version

# Kotlin (approved 2026-12-15): a Java runtime from Debian; detekt 1.23.8, Apache-2.0, from Maven
# Central, pinned by checksum (67 MB), finds dead code; ktfmt 0.65.1, Apache-2.0, from its GitHub
# release, pinned by the checksum GitHub publishes (68 MB), is the formatter. Launchers in
# image/bin: detekt and ktformat.
ARG DETEKT_VERSION=1.23.8
ARG DETEKT_CLI_SHA256=3afe89a11120303c73c9bdda3d8fe558dd9070a6937d27819ddc04b275381245
ARG KTFMT_VERSION=0.65.1
ARG KTFMT_SHA256=97caf2a7f78fe4d129e96b53d6df238d00540c2fc35cb930a86548ebfeb36da1
RUN set -eux; \
	apt-get update; \
	apt-get install -y --no-install-recommends openjdk-21-jre-headless; \
	apt-get clean; rm -rf /var/lib/apt/lists/*; \
	install -d -m 0755 /usr/local/lib/detekt /usr/local/lib/ktfmt; \
	curl -fsSL -o /usr/local/lib/detekt/detekt-cli.jar "https://repo1.maven.org/maven2/io/gitlab/arturbosch/detekt/detekt-cli/${DETEKT_VERSION}/detekt-cli-${DETEKT_VERSION}-all.jar"; \
	echo "$DETEKT_CLI_SHA256  /usr/local/lib/detekt/detekt-cli.jar" | sha256sum -c -; \
	curl -fsSL -o /usr/local/lib/ktfmt/ktfmt.jar "https://github.com/facebook/ktfmt/releases/download/v${KTFMT_VERSION}/ktfmt-${KTFMT_VERSION}-with-dependencies.jar"; \
	echo "$KTFMT_SHA256  /usr/local/lib/ktfmt/ktfmt.jar" | sha256sum -c -; \
	chmod 0644 /usr/local/lib/detekt/*.jar /usr/local/lib/ktfmt/*.jar
COPY bin/detekt bin/ktformat /usr/local/bin/
RUN detekt --version && printf 'fun f( ) = 1\n' > /tmp/t.kt && ktformat --fix /tmp/t.kt && ktformat /tmp/t.kt && rm /tmp/t.kt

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
