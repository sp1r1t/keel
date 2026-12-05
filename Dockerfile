FROM ubuntu:24.04

RUN apt-get update \
	&& apt-get install -y --no-install-recommends bash ca-certificates curl git gnupg jq less make ripgrep \
	&& install -d -m 0755 /etc/apt/keyrings \
	&& curl -fsSL https://downloads.claude.ai/keys/claude-code.asc -o /etc/apt/keyrings/claude-code.asc \
	&& test "$(gpg --show-keys --with-colons /etc/apt/keyrings/claude-code.asc | awk -F: '$1=="fpr"{print $10; exit}')" = 31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE \
	&& echo "deb [signed-by=/etc/apt/keyrings/claude-code.asc] https://downloads.claude.ai/claude-code/apt/stable stable main" > /etc/apt/sources.list.d/claude-code.list \
	&& apt-get update \
	&& apt-get install -y --no-install-recommends claude-code \
	&& rm -rf /var/lib/apt/lists/*

ARG AGENT_UID=1000
ARG AGENT_GID=1000

RUN userdel --remove ubuntu \
	&& groupadd --non-unique --gid "$AGENT_GID" agent \
	&& useradd --uid "$AGENT_UID" --gid "$AGENT_GID" --create-home --home-dir /sandbox --shell /bin/bash agent

RUN git config --system user.name agent && git config --system user.email agent@localhost

ENV CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
	DISABLE_AUTOUPDATER=1

WORKDIR /sandbox
USER ${AGENT_UID}:${AGENT_GID}
