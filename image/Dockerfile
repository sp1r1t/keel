# Keel sandbox image: Debian slim, the agent CLI and general command-line tools.
# Large toolchains (Android SDK, JDK, Gradle, adb) stay on the host; reach them with "host".
FROM debian:trixie-slim

RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		bash ca-certificates curl git gnupg jq less make ripgrep fd-find tree file \
		unzip zip xz-utils procps openssh-client python3 vim-tiny diffutils patch \
	&& ln -s /usr/bin/fdfind /usr/local/bin/fd \
	&& install -d -m 0755 /etc/apt/keyrings \
	&& curl -fsSL https://downloads.claude.ai/keys/claude-code.asc -o /etc/apt/keyrings/claude-code.asc \
	&& test "$(gpg --show-keys --with-colons /etc/apt/keyrings/claude-code.asc | awk -F: '$1=="fpr"{print $10; exit}')" = 31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE \
	&& echo "deb [signed-by=/etc/apt/keyrings/claude-code.asc] https://downloads.claude.ai/claude-code/apt/stable stable main" > /etc/apt/sources.list.d/claude-code.list \
	&& apt-get update \
	&& apt-get install -y --no-install-recommends claude-code \
	&& apt-get clean && rm -rf /var/lib/apt/lists/*

ARG AGENT_UID=1000
ARG AGENT_GID=1000
RUN groupadd --non-unique --gid "$AGENT_GID" agent \
	&& useradd --non-unique --uid "$AGENT_UID" --gid "$AGENT_GID" --create-home --home-dir /sandbox --shell /bin/bash agent \
	&& git config --system user.name agent && git config --system user.email agent@localhost \
	&& install -d -m 0755 /etc/claude-code

# The host client: the only program the network policy lets reach the broker.
ARG TARGETARCH
COPY host-linux-${TARGETARCH} /usr/local/bin/host

WORKDIR /sandbox
USER ${AGENT_UID}:${AGENT_GID}
