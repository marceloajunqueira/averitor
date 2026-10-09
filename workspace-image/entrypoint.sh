#!/bin/bash
# Entrypoint do ambiente de edição. Prepara o diretório do app, renderiza a configuração, instala em segundo plano as
# dependências Python do app (requirements.txt) e inicia o code-server (contracts/workspace-runtime.md).
set -euo pipefail

APP="${CRAFTERO_APP:?CRAFTERO_APP não definido}"
REPO_URL="${CRAFTERO_REPO_URL:?CRAFTERO_REPO_URL não definido}"
LOCALE="${CRAFTERO_LOCALE:-pt-BR}"
# agente de código escolhido na Receita: zoo-code (padrão) ou github-copilot (o chat próprio do code-server)
AGENT="${CRAFTERO_AGENT:-zoo-code}"
HOME_DIR="${HOME:-/home/craftero}"
WORKDIR="$HOME_DIR/$APP"
DATA_DIR="$HOME_DIR/.local/share/code-server"
GIT=/usr/bin/git

# 1. diretórios necessários (idempotente)
mkdir -p "$HOME_DIR/.craftero" "$HOME_DIR/.ssh" "$DATA_DIR/User" "$DATA_DIR/extensions" "$WORKDIR"
chmod 700 "$HOME_DIR/.ssh"

# 2. chave de implantação de escrita do repositório, se ainda não existir
CRED_HELPER=/usr/local/bin/git-credential-craftero
if [ -n "${CRAFTERO_GIT_HTTPS_URL:-}" ]; then
  # git por HTTPS com o token de quem usa o editor (o Craftero o grava em ~/.craftero/git-token); sem chave SSH do app
  REPO_URL="$CRAFTERO_GIT_HTTPS_URL"
  printf '%s\n' "$REPO_URL" | sed -E 's#^https?://([^/]+)/.*#\1#' > "$HOME_DIR/.craftero/git-host"
  rm -f "$HOME_DIR/.ssh/id_ed25519"
  $GIT config --global --replace-all credential.helper "$CRED_HELPER"
else
  rm -f "$HOME_DIR/.craftero/git-host" "$HOME_DIR/.craftero/git-token"
  $GIT config --global --unset credential.helper "$CRED_HELPER" 2>/dev/null || true
  if [ ! -f "$HOME_DIR/.ssh/id_ed25519" ] && [ -f /run/craftero/deploy-key ]; then
    install -m 600 /run/craftero/deploy-key "$HOME_DIR/.ssh/id_ed25519"
  fi
fi
if [ ! -f "$HOME_DIR/.ssh/config" ]; then
  cat > "$HOME_DIR/.ssh/config" <<'SSHCFG'
Host *
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
SSHCFG
  chmod 600 "$HOME_DIR/.ssh/config"
fi

# 3. repositório na primeira vez: init + fetch + checkout (não usa "git clone", que falharia porque o
#    AGENTS.md montado já existe na pasta)
if [ ! -d "$WORKDIR/.git" ]; then
  $GIT -C "$WORKDIR" init -q -b main
  $GIT -C "$WORKDIR" remote add origin "$REPO_URL"
fi
# a pasta persiste entre execuções: mantém o origin igual ao endereço atual do app (pode ter mudado na conexão)
$GIT -C "$WORKDIR" remote set-url origin "$REPO_URL"
if ! $GIT -C "$WORKDIR" rev-parse -q --verify HEAD >/dev/null 2>&1; then
  if $GIT -C "$WORKDIR" fetch -q origin main; then
    $GIT -C "$WORKDIR" reset -q --mixed origin/main
    # se o repositório rastreia AGENTS.md, o arquivo montado não pode ser sobrescrito
    if $GIT -C "$WORKDIR" ls-files --error-unmatch AGENTS.md >/dev/null 2>&1; then
      $GIT -C "$WORKDIR" update-index --skip-worktree AGENTS.md
    fi
    $GIT -C "$WORKDIR" checkout-index -a -f -q
    $GIT -C "$WORKDIR" branch -q --set-upstream-to=origin/main main || true
  else
    echo "aviso: não foi possível obter o repositório agora; tente reiniciar o ambiente" >&2
  fi
fi
# o AGENTS.md vem da Receita e nunca é commitado
mkdir -p "$WORKDIR/.git/info"
grep -qxF 'AGENTS.md' "$WORKDIR/.git/info/exclude" 2>/dev/null || echo 'AGENTS.md' >> "$WORKDIR/.git/info/exclude"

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
  AGENT_SETTINGS='{ "chat.commandCenter.enabled": true, "chat.disableAIFeatures": false }'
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
printf '{ "locale": "%s" }\n' "$LOCALE_LC" > "$DATA_DIR/argv.json"

# 4b. extensões baseline: ficam somente leitura em /opt/extensions e entram na lista do usuário pelo caminho absoluto
# (o code-server não tem opção para um segundo diretório de extensões). A baseline vale sobre entradas antigas dela;
# o que o usuário instalou é mantido. Com o Copilot como agente, o Zoo Code sai da lista (não aparece nem abre sozinho).
DROP_EXT=""
if [ "$AGENT" = "github-copilot" ]; then DROP_EXT="zoocodeorganization.zoo-code"; fi
EXT_DIR="$DATA_DIR/extensions"
if [ -f /opt/extensions/extensions.json ]; then
  BASE_EXT=$(jq -c 'map(del(.relativeLocation))' /opt/extensions/extensions.json 2>/dev/null || echo '[]')
  USER_EXT='[]'
  if [ -f "$EXT_DIR/extensions.json" ]; then USER_EXT=$(cat "$EXT_DIR/extensions.json"); fi
  if MERGED=$(jq -c -n --argjson base "$BASE_EXT" --argjson user "$USER_EXT" --arg drop "$DROP_EXT" \
      '($base + $user) | unique_by(.identifier.id | ascii_downcase) | map(select((.identifier.id | ascii_downcase) != $drop))' 2>/dev/null); then
    printf '%s' "$MERGED" > "$EXT_DIR/extensions.json"
  else
    echo "aviso: não foi possível registrar as extensões da imagem" >&2
  fi
fi

# 4c. dependências Python do app: instala o requirements.txt do repositório em segundo plano, sem atrasar o editor.
# Só reinstala quando o arquivo muda (o hash fica em ~/.craftero); os pacotes ficam em ~/.local, que persiste.
# O andamento fica em ~/.craftero/deps.status (installing, done ou failed) e a saída do pip em deps.log.
DEPS_DIR="$HOME_DIR/.craftero"
install_deps() {
  local req="$WORKDIR/requirements.txt" sum
  if [ ! -f "$req" ]; then rm -f "$DEPS_DIR/deps.status"; return 0; fi
  sum=$(sha256sum "$req" | cut -d' ' -f1)
  if [ "$(cat "$DEPS_DIR/requirements.sha256" 2>/dev/null)" = "$sum" ]; then
    echo done > "$DEPS_DIR/deps.status"
    return 0
  fi
  echo installing > "$DEPS_DIR/deps.status"
  if timeout 1200 python3 -m pip install --user --no-input -r "$req" > "$DEPS_DIR/deps.log" 2>&1; then
    echo "$sum" > "$DEPS_DIR/requirements.sha256"
    echo done > "$DEPS_DIR/deps.status"
  else
    echo failed > "$DEPS_DIR/deps.status"
  fi
}
install_deps &

# 5. inicia o code-server (extensões do usuário no diretório do app; baseline somente leitura na imagem)
exec code-server \
  --auth none \
  --bind-addr 0.0.0.0:13337 \
  --locale "$LOCALE_LC" \
  --user-data-dir "$DATA_DIR" \
  --extensions-dir "$DATA_DIR/extensions" \
  --disable-telemetry \
  --disable-update-check \
  "$WORKDIR"
