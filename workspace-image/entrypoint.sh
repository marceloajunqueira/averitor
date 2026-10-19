#!/bin/bash
# Entrypoint do ambiente de edição com code-server. O preparo comum (pastas, git, repositório, dependências Python) está em
# lib/common.sh; aqui ficam a configuração do code-server e o início dele (contracts/workspace-runtime.md).
set -euo pipefail

# shellcheck source=lib/common.sh
. /usr/local/lib/averitor/common.sh

# agente de código escolhido na Receita: zoo-code (padrão) ou github-copilot (o chat próprio do code-server)
AGENT="${AVERITOR_AGENT:-zoo-code}"
DATA_DIR="$HOME_DIR/.local/share/code-server"
# Histórico de chats, configurações e caches do Zoo Code. Fica FORA do globalStorage do code-server de propósito: o code-server
# apaga a pasta globalStorage/<extensão> quando a última versão dela na pasta do usuário é removida (por exemplo, uma
# atualização da extensão desfeita por este entrypoint ou por uma imagem nova), e isso levava junto todos os chats.
ZOO_STORAGE="$HOME_DIR/.local/share/zoo-code-storage"

# 1 a 3. pastas, credencial do git e repositório (lib/common.sh), mais as pastas do code-server
mkdir -p "$DATA_DIR/User" "$DATA_DIR/extensions"
averitor_prepare_repo

# 3b. Spec Kit: copia da imagem os modelos (.specify) e os comandos do chat do agente da Receita (.github/skills no Copilot,
# .roo/commands no Zoo Code) para a pasta do app. Cada parte é copiada uma única vez (só se ainda não existir); depois disso os
# arquivos são do app, versionados e editáveis.
#
# Por enquanto o Spec Kit só é instalado para o GitHub Copilot: nos demais agentes (Zoo Code, OpenCode) ele fica desativado,
# porque os comandos entravam no contexto de toda chamada e pesavam no limite de tokens por minuto da API.
averitor_install_speckit() {
  local src=/opt/speckit marker
  [ -d "$src/common" ] || return 0
  [ "$AGENT" = "github-copilot" ] || return 0
  if [ ! -e "$WORKDIR/.specify" ]; then
    cp -r "$src/common/." "$WORKDIR/" || echo "aviso: não foi possível copiar o Spec Kit" >&2
  fi
  marker=".github/skills/speckit-plan"
  [ -e "$WORKDIR/$marker" ] || cp -r "$src/copilot/." "$WORKDIR/" || echo "aviso: não foi possível copiar os comandos do Spec Kit" >&2
  # Para reativar no Zoo Code, volte a tratar AGENT=zoo-code acima e use este bloco:
  # marker=".roo/commands/speckit-plan.md"
  # [ -e "$WORKDIR/$marker" ] || cp -r "$src/zoo/." "$WORKDIR/" || echo "aviso: não foi possível copiar os comandos do Spec Kit" >&2
}
averitor_install_speckit

# 3c. traz para ZOO_STORAGE o que o Zoo Code já tinha gravado no globalStorage (move, sem copiar: mesmo disco, instantâneo, e
# só o que ainda não existe no destino, então nunca sobrescreve chats). Antes do code-server abrir, para a extensão já achar tudo.
averitor_move_zoo_storage() {
  local old="$DATA_DIR/User/globalStorage/zoocodeorganization.zoo-code" sub e
  mkdir -p "$ZOO_STORAGE"
  [ -d "$old" ] || return 0
  for sub in tasks settings; do
    [ -d "$old/$sub" ] || continue
    mkdir -p "$ZOO_STORAGE/$sub"
    for e in "$old/$sub"/* "$old/$sub"/.[!.]*; do
      [ -e "$e" ] || continue
      [ -e "$ZOO_STORAGE/$sub/$(basename "$e")" ] || mv -n "$e" "$ZOO_STORAGE/$sub/" \
        || echo "aviso: não foi possível mover $e para $ZOO_STORAGE/$sub" >&2
    done
  done
}
if [ "$AGENT" = "zoo-code" ]; then averitor_move_zoo_storage; fi

# 4. configuração do code-server: padrões + o que a Receita definiu (AVERITOR_EDITOR_CONFIG)
BASE_SETTINGS=$(cat <<'JSON'
{
  "files.autoSave": "afterDelay",
  "editor.fontSize": 14,
  "files.readonlyFromPermissions": true,
  "files.readonlyInclude": { "**/AGENTS.md": true },
  "files.exclude": { "**/.roo": true },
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
  AGENT_SETTINGS=$(jq -n -c --arg storage "$ZOO_STORAGE" '{
  "zoo-code.autoImportSettingsPath": "/run/averitor/zoo-settings.json",
  "zoo-code.customStoragePath": $storage,
  "workbench.secondarySideBar.defaultVisibility": "hidden",
  "chat.commandCenter.enabled": false,
  "chat.disableAIFeatures": true
}')
fi
EDITOR_SETTINGS='{}'
if [ -n "${AVERITOR_EDITOR_CONFIG:-}" ]; then
  EDITOR_SETTINGS=$(printf '%s' "$AVERITOR_EDITOR_CONFIG" | jq -c '(.settings // {})' 2>/dev/null || echo '{}')
fi
# O settings.json é regerado a cada ligação, mas o que a pessoa mudou nele é mantido: ficam as chaves que diferem do que o
# Averitor gerou da última vez (~/.averitor/settings.generated.json). A ordem é padrões < pessoa < agente < Receita, então o que
# o agente e a Receita definem sempre vale.
SETTINGS_FILE="$DATA_DIR/User/settings.json"
GENERATED_FILE="$HOME_DIR/.averitor/settings.generated.json"
USER_SETTINGS='{}'
if [ -f "$SETTINGS_FILE" ]; then
  PREV_SETTINGS='{}'
  if [ -f "$GENERATED_FILE" ]; then PREV_SETTINGS=$(cat "$GENERATED_FILE"); fi
  USER_SETTINGS=$(jq -c --argjson prev "$PREV_SETTINGS" 'with_entries(select(.value != $prev[.key]))' "$SETTINGS_FILE" 2>/dev/null) \
    || { USER_SETTINGS='{}'; echo "aviso: não foi possível ler o settings.json do editor; as mudanças dele não foram mantidas" >&2; }
fi
jq -s '.[0] * .[1] * .[2] * .[3]' <(printf '%s' "$BASE_SETTINGS") <(printf '%s' "$USER_SETTINGS") <(printf '%s' "$AGENT_SETTINGS") <(printf '%s' "$EDITOR_SETTINGS") > "$SETTINGS_FILE.new" \
  && mv "$SETTINGS_FILE.new" "$SETTINGS_FILE" && cp "$SETTINGS_FILE" "$GENERATED_FILE"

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
  # Entre a versão da imagem e a instalada pelo usuário (atualização), vale a mais nova; em empate, a da imagem. Antes valia sempre
  # a da imagem, o que desfazia toda atualização da extensão a cada religada.
  if MERGED=$(jq -c -n --argjson base "$BASE_EXT" --argjson user "$USER_EXT" --argjson drop "$DROP_EXT" \
      '($user + $base) | group_by(.identifier.id | ascii_downcase) | map(max_by(.version // "0" | split(".") | map(tonumber? // 0)))
       | map(select((.identifier.id | ascii_downcase) as $id | ($drop | index($id)) == null))' 2>/dev/null); then
    printf '%s' "$MERGED" > "$EXT_DIR/extensions.json"
  else
    echo "aviso: não foi possível registrar as extensões da imagem" >&2
  fi
fi

# 4c. dependências Python do app em segundo plano (lib/common.sh)
averitor_install_all &

# 5. inicia o code-server (extensões do usuário no diretório do app; baseline somente leitura na imagem)
averitor_step agent
exec code-server \
  --auth none \
  --bind-addr 0.0.0.0:13337 \
  --locale "$LOCALE_LC" \
  --user-data-dir "$DATA_DIR" \
  --extensions-dir "$DATA_DIR/extensions" \
  --disable-telemetry \
  --disable-update-check \
  "$WORKDIR"
