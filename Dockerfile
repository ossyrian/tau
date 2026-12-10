# tau proxy
FROM golang:1.27 AS proxy

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ internal/
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -trimpath -o /out/tau-proxy ./cmd/tau-proxy

# actual tau runtime
FROM debian:stable-slim

RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      zsh tmux curl ca-certificates locales procps socat \
    && rm -rf /var/lib/apt/lists/*

# pi needs Node
RUN curl -fsSL https://deb.nodesource.com/setup_24.x | bash - && \
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nodejs && \
    rm -rf /var/lib/apt/lists/*

RUN sed -i 's/^# *\(en_US.UTF-8\)/\1/' /etc/locale.gen && locale-gen
ENV LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8

ARG TREEHOUSE_VERSION=v3.1.6
RUN arch="$(dpkg --print-architecture)" && \
    curl -fsSL "https://github.com/kunchenguid/treehouse/releases/download/${TREEHOUSE_VERSION}/treehouse-${TREEHOUSE_VERSION}-linux-${arch}.tar.gz" \
      | tar xz -C /usr/local/bin treehouse

# Source for the md2html package in config.yaml, which installs it from here.
COPY tools/md2html/ /opt/tau/tools/md2html/

# pi itself
RUN npm install -g --ignore-scripts --no-fund --no-audit @earendil-works/pi-coding-agent

# in-container tmux. RGB makes tmux pass 24-bit colour to the outer terminal;
# COLORTERM tells programs in a pane (Pi) that they may send it.
RUN mkdir -p /etc/tau && \
    printf '%s\n' \
      'set -g status off' \
      'set -g mouse on' \
      'set -g remain-on-exit off' \
      'set -g detach-on-destroy on' \
      'set -g default-terminal "tmux-256color"' \
      'set -ga terminal-features ",*:RGB"' \
      'set-environment -g COLORTERM truecolor' \
      'set -g extended-keys on' \
      'set -g extended-keys-format csi-u' \
      > /etc/tau/tmux.conf

# Pi reads the clipboard through xclip. This stand-in answers from an image that
# tau saves from the host clipboard on Ctrl+V.
COPY tools/clipboard/xclip /usr/local/bin/xclip

# Rules: git runs the dispatcher for every hook. It runs the repo's own hook,
# then `tau-rules commit` on pre-commit, which only prints suggestions.
# ast-grep's language server only checks files under the config's directory, so
# the config for the rules sits at /. lsp-realpath fixes ast-grep's handling of
# the /workspace symlink. See "Rules" in the README.
COPY tools/git-hooks/ /opt/tau/git-hooks/
COPY tools/lsp-realpath/lsp-realpath /usr/local/bin/lsp-realpath
COPY tools/tau-rules/tau-rules /usr/local/bin/tau-rules
RUN cd /opt/tau/git-hooks && \
    for hook in applypatch-msg pre-applypatch post-applypatch pre-commit pre-merge-commit \
      prepare-commit-msg commit-msg post-commit pre-rebase post-checkout post-merge pre-push \
      post-rewrite push-to-checkout sendemail-validate post-index-change reference-transaction; do \
      ln -s dispatch "$hook"; \
    done && \
    printf '[core]\n\thooksPath = /opt/tau/git-hooks\n' >> /etc/gitconfig && \
    install -d -m 0755 /opt/tau/rules/ast-grep && \
    printf 'ruleDirs:\n  - /opt/tau/rules/ast-grep\n' > /tau-rules.sgconfig.yml

# tau-relay allows the container to talk to a browser on the host machine
COPY tau-relay /usr/local/bin/tau-relay
COPY --from=proxy /out/tau-proxy /usr/local/bin/tau-proxy

# profile users/groups/permissions
RUN groupadd -g 1100 tau-shared && \
    groupadd -g 1101 tau-clients && \
    groupadd -g 1102 tau-proxies && \
    useradd -m -u 1000 -d /home/pi -s /bin/zsh -G tau-shared,tau-clients pi && \
    chmod 700 /home/pi && \
    install -d -m 2770 -o root -g tau-shared /srv/shared /srv/shared/workspace && \
    ln -s /srv/shared/workspace /workspace && \
    install -d -m 0755 /run/tau-proxy /opt/tau/shims

# default user
USER pi
WORKDIR /srv/shared/workspace
ENV PATH="/opt/tau/shims:/home/pi/.local/bin:/home/pi/scripts:$PATH"

# DO NOT REMOVE: the following line installs any packages in your tau config
# @tau:packages

# in-container treehouse config
RUN mkdir -p /home/pi/.treehouse /home/pi/share /home/pi/.config/tau && \
    ln -s /home/pi/.pi/agent/treehouse /home/pi/.config/treehouse

COPY --chown=pi:pi zshrc.base /home/pi/.zshrc

CMD ["tau-relay"]
