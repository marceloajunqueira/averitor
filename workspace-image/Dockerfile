# Imagem do ambiente de edição do Craftero: code-server + Zoo Code + pacote pt-BR.
# Parte da base comum (Dockerfile.base: Python, Streamlit, git, usuário e lib/common.sh). As dependências Python de cada app
# (requirements.txt) que a base não tem são instaladas pelo entrypoint ao ligar o ambiente, em ~/.local, que persiste entre
# as ligações (contracts/workspace-runtime.md).
# Build: docker build -t craftero-workspace workspace-image/
#        (a base local é craftero-workspace-base:dev; outra se troca com --build-arg BASE_IMAGE=...)

ARG BASE_IMAGE=craftero-workspace-base:dev
FROM ${BASE_IMAGE}

# vazio = a versão mais recente do code-server; para reproduzir um build, informe --build-arg CODE_SERVER_VERSION=x.y.z
ARG CODE_SERVER_VERSION=
LABEL craftero.image="1" \
      org.opencontainers.image.source="https://github.com/marceloajunqueira/craftero"

USER root

# code-server (a mais recente, ou a versão do build-arg)
RUN curl -fsSL https://code-server.dev/install.sh | sh -s -- ${CODE_SERVER_VERSION:+--version "${CODE_SERVER_VERSION}"} \
 && code-server --version \
 && rm -rf /root/.cache /tmp/*

# extensões baseline, somente leitura, fora do diretório persistente do usuário
RUN mkdir -p /opt/extensions \
 && code-server --extensions-dir /opt/extensions --install-extension ZooCodeOrganization.zoo-code \
 && code-server --extensions-dir /opt/extensions --install-extension MS-CEINTL.vscode-language-pack-pt-BR \
 && chmod -R a+rX /opt/extensions

# GitHub Copilot e Copilot Chat (agente github-copilot da Receita). O code-server usa o Open VSX, que não os tem: só esta
# instalação aponta para a galeria da Microsoft. O entrypoint tira as duas da lista quando o agente é outro. Se a galeria
# recusar, a imagem sai sem elas (o agente github-copilot fica sem chat) em vez de quebrar o build.
RUN export EXTENSIONS_GALLERY='{"serviceUrl":"https://marketplace.visualstudio.com/_apis/public/gallery","cacheUrl":"https://vscode.blob.core.windows.net/gallery/index","itemUrl":"https://marketplace.visualstudio.com/items"}' \
 && for ext in GitHub.copilot GitHub.copilot-chat; do \
      code-server --extensions-dir /opt/extensions --install-extension "$ext" --force \
        || echo "aviso: não foi possível instalar $ext"; \
    done \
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

COPY entrypoint.sh /usr/local/bin/craftero-entrypoint
RUN chmod 0755 /usr/local/bin/craftero-entrypoint

# Spec Kit pronto (modelos e comandos do chat de cada agente, sem a constitution do projeto): o entrypoint copia para a pasta do app
COPY speckit/ /opt/speckit/
RUN chmod -R a+rX /opt/speckit && chmod 0755 /opt/speckit/common/.specify/scripts/bash/*.sh

USER craftero
ENTRYPOINT ["/usr/local/bin/craftero-entrypoint"]
