#!/bin/bash
# Entrypoint do ambiente de edição com code-server. O preparo comum (pastas, git, repositório, dependências Python) está em
# lib/common.sh; aqui ficam a configuração do code-server e o início dele (contracts/workspace-runtime.md).
set -euo pipefail

# shellcheck source=lib/common.sh
. /usr/local/lib/craftero/common.sh

# agente de código escolhido na Receita: zoo-code (padrão) ou github-copilot (o chat próprio do code-server)
AGENT="${CRAFTERO_AGENT:-zoo-code}"
DATA_DIR="$HOME_DIR/.local/share/code-server"

# 1 a 3. pastas, credencial do git e repositório (lib/common.sh), mais as pastas do code-server
mkdir -p "$DATA_DIR/User" "$DATA_DIR/extensions"
craftero_prepare_repo

# 3b. Spec Kit (só com o Copilot): copia os comandos do chat (.github/skills) e os modelos (.specify) da imagem para a pasta do
# app, uma única vez; depois disso os arquivos são do app (versionados e editáveis).
if [ "$AGENT" = "github-copilot" ] && [ -d /opt/speckit ] && [ ! -e "$WORKDIR/.specify" ]; then
  cp -r /opt/speckit/. "$WORKDIR/" || echo "aviso: não foi possível copiar o Spec Kit" >&2
fi

# 4. configuração do code-server: padrões + o que a Receita definiu (CRAFTERO_EDITOR_CONFIG)
BASE_SETTINGS=$(cat <<'JSON'
{
  "files.autoSave": "afterDelay",
  "editor.fontSize": 14,
  "files.readonlyFromPermissions": true,
  "files.readonlyInclude": { "**/AGENTS.md": true },
  "git.openRepositoryInParentFolders": "always",
  "workbench.startupEditor": "none",
  "workbench.colorTheme": "Default Dark Modern",
  "security.workspace.trust.enabled": false,
  "telemetry.telemetryLevel": "off",
  "update.mode": "none"
}
JSON
)
if [ "$AGENT" = "github-copilot" ]; then
  AGENT_SETTINGS='{ "chat.commandCenter.enabled": true, "chat.disableAIFeatures": false, "github.copilot.enable": { "*": true }, "workbench.secondarySideBar.defaultVisibility": "visible" }'
else
  AGENT_SETTINGS=$(cat <<'JSON'
{
  "zoo-code.autoImportSettingsPath": "/run/craftero/zoo-settings.json",
  "workbench.secondarySideBar.defaultVisibility": "hidden",
  "chat.commandCenter.enabled": false,
  "chat.disableAIFeatures": true
}
JSON
)
fi
EDITOR_SETTINGS='{}'
if [ -n "${CRAFTERO_EDITOR_CONFIG:-}" ]; then
  EDITOR_SETTINGS=$(printf '%s' "$CRAFTERO_EDITOR_CONFIG" | jq -c '(.settings // {})' 2>/dev/null || echo '{}')
fi
jq -s '.[0] * .[1] * .[2]' <(printf '%s' "$BASE_SETTINGS") <(printf '%s' "$AGENT_SETTINGS") <(printf '%s' "$EDITOR_SETTINGS") > "$DATA_DIR/User/settings.json"

LOCALE_LC=$(printf '%s' "$LOCALE" | tr 'A-Z_' 'a-z-')
# o code-server usa "en" para o inglês (embutido); só o pt-BR tem pacote de idioma na imagem
case "$LOCALE_LC" in en*) LOCALE_LC=en ;; esac
printf '{ "locale": "%s" }\n' "$LOCALE_LC" > "$DATA_DIR/argv.json"

# 4b. extensões baseline: ficam somente leitura em /opt/extensions e entram na lista do usuário pelo caminho absoluto
# (o code-server não tem opção para um segundo diretório de extensões). A baseline vale sobre entradas antigas dela;
# o que o usuário instalou é mantido. Cada agente só vê as extensões dele: com o Copilot o Zoo Code sai da lista (não
# aparece nem abre sozinho) e, com o Zoo Code, saem o Copilot e o Copilot Chat.
DROP_EXT='["github.copilot","github.copilot-chat"]'
if [ "$AGENT" = "github-copilot" ]; then DROP_EXT='["zoocodeorganization.zoo-code"]'; fi
EXT_DIR="$DATA_DIR/extensions"
if [ -f /opt/extensions/extensions.json ]; then
  BASE_EXT=$(jq -c 'map(del(.relativeLocation))' /opt/extensions/extensions.json 2>/dev/null || echo '[]')
  USER_EXT='[]'
  if [ -f "$EXT_DIR/extensions.json" ]; then USER_EXT=$(cat "$EXT_DIR/extensions.json"); fi
  if MERGED=$(jq -c -n --argjson base "$BASE_EXT" --argjson user "$USER_EXT" --argjson drop "$DROP_EXT" \
      '($base + $user) | unique_by(.identifier.id | ascii_downcase) | map(select((.identifier.id | ascii_downcase) as $id | ($drop | index($id)) == null))' 2>/dev/null); then
    printf '%s' "$MERGED" > "$EXT_DIR/extensions.json"
  else
    echo "aviso: não foi possível registrar as extensões da imagem" >&2
  fi
fi

# 4c. dependências Python do app em segundo plano (lib/common.sh)
craftero_install_all &

# 5. inicia o code-server (extensões do usuário no diretório do app; baseline somente leitura na imagem)
craftero_step agent
exec code-server \
  --auth none \
  --bind-addr 0.0.0.0:13337 \
  --locale "$LOCALE_LC" \
  --user-data-dir "$DATA_DIR" \
  --extensions-dir "$DATA_DIR/extensions" \
  --disable-telemetry \
  --disable-update-check \
  "$WORKDIR"
