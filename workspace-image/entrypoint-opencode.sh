#!/bin/bash
# Entrypoint do ambiente com o OpenCode (agente de conversa, sem code-server). O preparo comum (pastas, git, repositório,
# dependências Python) está em lib/common.sh (contracts/workspace-runtime.md, seção 5); aqui ficam a configuração do
# OpenCode, o início dele em :13337 e o desligamento limpo.
set -euo pipefail

# As variáveis CRAFTERO_TEST_* só existem para testar este script fora da imagem.
# shellcheck source=lib/common.sh
. "${CRAFTERO_TEST_LIB:-/usr/local/lib/craftero}/common.sh"

RUN_DIR="${CRAFTERO_TEST_RUN_DIR:-/run/craftero}"
SHARE_DIR="${CRAFTERO_TEST_SHARE_DIR:-/usr/local/share/craftero}"
PORT="${CRAFTERO_TEST_PORT:-13337}"
CONFIG_DIR="$HOME_DIR/.config/opencode"
DATA_DIR="$HOME_DIR/.local/share/opencode"
NOTICE_FILE="$HOME_DIR/.craftero/agent-notice.txt"
START_TIMEOUT="${CRAFTERO_AGENT_START_TIMEOUT:-60}"

craftero_prepare_repo
mkdir -p "$CONFIG_DIR/plugin" "$DATA_DIR"

# Plugin que registra os comandos da IA em ~/.craftero/agent-actions.jsonl (auditoria).
install -m 0644 "$SHARE_DIR/opencode-audit.js" "$CONFIG_DIR/plugin/craftero-audit.js"

# A política vem da Receita. O opencode.json da pasta do app vence o arquivo de OPENCODE_CONFIG, mas o conteúdo inline
# vence o do projeto: a IA não amplia a própria política (research.md, R6). O conteúdo não tem segredo: a chave é {file:}.
export OPENCODE_CONFIG="$RUN_DIR/opencode.json"
OPENCODE_CONFIG_CONTENT="$(cat "$OPENCODE_CONFIG")"
export OPENCODE_CONFIG_CONTENT
# sem atualização automática, compartilhamento, consulta de modelos e download de LSP: nada sai para o fornecedor
export OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_SHARE=1 OPENCODE_DISABLE_MODELS_FETCH=1 OPENCODE_DISABLE_LSP_DOWNLOAD=1
export BROWSER=/bin/true

craftero_install_deps &

AGENT_PID=""

start_agent() {
  craftero_step agent
  (cd "$WORKDIR" && exec opencode web --hostname 0.0.0.0 --port "$PORT") &
  AGENT_PID=$!
}

# Espera a interface responder; falha só se o processo morrer (uma ligação lenta não é falha).
wait_healthy() {
  local i
  for ((i = 0; i < START_TIMEOUT; i++)); do
    kill -0 "$AGENT_PID" 2>/dev/null || return 1
    if curl -fsS "http://127.0.0.1:$PORT/global/health" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 0
}

# Uma versão nova que não consegue ler o estado gravado não pode apagá-lo: o estado vai para *.bak, o agente inicia
# limpo e a SPA avisa a pessoa pelo código state_reset.
reset_state() {
  local bak
  bak="$DATA_DIR.bak.$(date +%s)"
  mv "$DATA_DIR" "$bak"
  mkdir -p "$DATA_DIR"
  echo "state_reset" > "$NOTICE_FILE"
  echo "aviso: o estado do agente não pôde ser lido; guardado em $bak" >&2
}

stop_all() {
  local pid
  # o app da prévia é iniciado por exec, fora deste processo: o PID fica em ~/.craftero/preview.pid
  if pid=$(cat "$HOME_DIR/.craftero/preview.pid" 2>/dev/null) && [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; fi
  if [ -n "$AGENT_PID" ]; then
    kill "$AGENT_PID" 2>/dev/null || true
    wait "$AGENT_PID" 2>/dev/null || true
  fi
  exit 0
}
trap stop_all TERM INT

start_agent
if ! wait_healthy; then
  wait "$AGENT_PID" 2>/dev/null || true
  if [ -n "$(ls -A "$DATA_DIR" 2>/dev/null)" ]; then
    reset_state
    start_agent
    wait_healthy || { echo "erro: o agente não iniciou" >&2; exit 1; }
  else
    echo "erro: o agente não iniciou" >&2
    exit 1
  fi
fi

wait "$AGENT_PID"
