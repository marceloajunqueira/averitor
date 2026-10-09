# Imagem do ambiente de edição do Craftero: code-server + Zoo Code + pacote pt-BR.
# Imagem mínima: só Python, git e o editor. As dependências Python de cada app (requirements.txt) são instaladas
# pelo entrypoint ao ligar o ambiente, em ~/.local, que persiste entre as ligações (contracts/workspace-runtime.md).
# Build: docker build -t craftero-workspace workspace-image/

FROM debian:bookworm-slim

ARG CODE_SERVER_VERSION=4.100.3
LABEL craftero.image="1" \
      org.opencontainers.image.source="https://github.com/marceloajunqueira/craftero"

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl git openssh-client ripgrep jq locales procps unzip \
      python3 python3-pip python3-venv \
 && sed -i 's/^# *pt_BR.UTF-8/pt_BR.UTF-8/' /etc/locale.gen && locale-gen \
 && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man

# code-server (versão fixa)
RUN curl -fsSL https://code-server.dev/install.sh | sh -s -- --version "${CODE_SERVER_VERSION}" \
 && rm -rf /root/.cache /tmp/*

# usuário sem privilégios (uid/gid 1000, igual a CRAFTERO_WORKSPACE_UID); sem sudo
RUN groupadd -g 1000 craftero && useradd -m -u 1000 -g 1000 -s /bin/bash craftero

# extensões baseline, somente leitura, fora do diretório persistente do usuário
RUN mkdir -p /opt/extensions \
 && code-server --extensions-dir /opt/extensions --install-extension ZooCodeOrganization.zoo-code \
 && code-server --extensions-dir /opt/extensions --install-extension MS-CEINTL.vscode-language-pack-pt-BR \
 && chmod -R a+rX /opt/extensions

# O Zoo Code procura o ripgrep no appRoot do code-server (caminho clássico do VS Code) e o
# code-server só traz o pacote "ripgrep-universal"; o link evita "Could not find ripgrep binary".
RUN set -eu; \
    APP_ROOT="$(find /usr/lib/code-server -maxdepth 3 -type d -name vscode | head -1)"; \
    if [ -n "$APP_ROOT" ]; then \
      mkdir -p "$APP_ROOT/node_modules/@vscode/ripgrep/bin"; \
      ln -sf "$(command -v rg)" "$APP_ROOT/node_modules/@vscode/ripgrep/bin/rg"; \
    fi; \
    for ext in /opt/extensions/zoocodeorganization.zoo-code-*; do \
      [ -d "$ext" ] || continue; \
      mkdir -p "$ext/bin" "$ext/node_modules/@vscode/ripgrep/bin"; \
      ln -sf "$(command -v rg)" "$ext/bin/rg"; \
      ln -sf "$(command -v rg)" "$ext/node_modules/@vscode/ripgrep/bin/rg"; \
    done

# Abre o painel do Zoo Code sozinho (script injetado no workbench; frágil a mudanças de versão:
# se parar de funcionar após atualizar o code-server, o seletor está em workbench-inject.html).
COPY workbench-inject.html /tmp/workbench-inject.html
RUN set -eu; \
    APP_ROOT="$(find /usr/lib/code-server -maxdepth 3 -type d -name vscode | head -1)"; \
    WB="$APP_ROOT/out/vs/code/browser/workbench/workbench.html"; \
    if [ -f "$WB" ] && ! grep -q 'auto-open-zoo-code' "$WB"; then cat /tmp/workbench-inject.html >> "$WB"; fi; \
    rm -f /tmp/workbench-inject.html

# /usr/local/bin vem antes de /usr/bin no PATH: este wrapper de git aplica a identidade de quem está usando
COPY git-identity-wrapper.sh /usr/local/bin/git
COPY entrypoint.sh /usr/local/bin/craftero-entrypoint
COPY lib/common.sh /usr/local/lib/craftero/common.sh
COPY git-credential-craftero.sh /usr/local/bin/git-credential-craftero
RUN chmod 0755 /usr/local/bin/git /usr/local/bin/craftero-entrypoint /usr/local/bin/git-credential-craftero \
 && chmod 0644 /usr/local/lib/craftero/common.sh

# O Debian bloqueia "pip install" fora de um venv (PEP 668). O ambiente é isolado e descartável, então o pip pode instalar
# em ~/.local (pasta persistente do app), e os comandos instalados (streamlit, etc.) ficam no PATH.
# PIP_NO_CACHE_DIR: o cache do pip não pode crescer dentro do disco do app.
ENV LANG=pt_BR.UTF-8 LC_ALL=pt_BR.UTF-8 HOME=/home/craftero PIP_BREAK_SYSTEM_PACKAGES=1 \
    PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PATH=/home/craftero/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
USER craftero
WORKDIR /home/craftero
EXPOSE 13337
ENTRYPOINT ["/usr/local/bin/craftero-entrypoint"]
