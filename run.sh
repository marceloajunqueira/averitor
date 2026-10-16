#!/usr/bin/env bash
# Sobe o Averitor para testes locais (reconstrói o que mudou) com um login de teste (cmd/devidp).
# Opções via ambiente ou .env.local: ADMIN_EMAIL, PORT (8081), IDP_PORT (9090), PUBLIC_URL, IDP_PUBLIC_URL,
# AVERITOR_OIDC_ISSUER/CLIENT_ID/CLIENT_SECRET (com OIDC real o login de teste não sobe),
# AVERITOR_WORKSPACE_IMAGE, AVERITOR_DOCKER_HOST.
# Dentro do code-server, PUBLIC_URL sai de VSCODE_PROXY_URI (o navegador acessa por um proxy com prefixo).
set -euo pipefail

cd "$(dirname "$0")"
export PATH="$HOME/.local/go/bin:$HOME/.local/node/bin:$PATH"
[ -f .env.local ] && { set -a; . ./.env.local; set +a; }

PORT="${PORT:-8081}" # 8080 costuma ser do code-server
IDP_PORT="${IDP_PORT:-9090}"
DATA="$PWD/.data"
mkdir -p "$DATA" bin

# o Averitor exige o Docker (ambientes de edição); falhar aqui é mais claro do que subir e quebrar na criação do app
DOCKER_TARGET="${AVERITOR_DOCKER_HOST:-${DOCKER_HOST:-unix:///var/run/docker.sock}}"
if ! docker -H "$DOCKER_TARGET" version --format '{{.Server.Version}}' >/dev/null 2>&1; then
  echo "!! O Docker não responde em $DOCKER_TARGET." >&2
  echo "   O Averitor precisa de um daemon Docker acessível (o cliente 'docker' sozinho não basta)." >&2
  echo "   Inicie o Docker, monte o socket do host neste ambiente ou aponte AVERITOR_DOCKER_HOST (.env.local)." >&2
  exit 1
fi

if [ ! -f web/dist/index.html ] || [ -n "$(find web/src web/index.html -newer web/dist/index.html -print -quit)" ]; then
  echo ">> construindo o front-end"
  (cd web && { [ -d node_modules ] || npm ci; } && npm run build)
fi
echo ">> construindo o Averitor"
CGO_ENABLED=0 go build -o bin/averitor ./cmd/averitor

# a chave que criptografa as credenciais fica guardada; perdê-la torna as conexões salvas ilegíveis
[ -f "$DATA/secret.key" ] || { head -c 32 /dev/urandom | base64 > "$DATA/secret.key"; chmod 600 "$DATA/secret.key"; }

# endereço que o navegador usa; com proxy de prefixo (code-server) vem de VSCODE_PROXY_URI
proxied() { [ -n "${VSCODE_PROXY_URI:-}" ] && { local u="${VSCODE_PROXY_URI//\{\{port\}\}/$1}"; echo "${u%/}"; }; }
PUBLIC_URL="${PUBLIC_URL:-$(proxied "$PORT" || true)}"
PUBLIC_URL="${PUBLIC_URL:-http://localhost:$PORT}"
IDP_PUBLIC_URL="${IDP_PUBLIC_URL:-$(proxied "$IDP_PORT" || true)}"
IDP_PUBLIC_URL="${IDP_PUBLIC_URL:-http://localhost:$IDP_PORT}"

pids=()
cleanup() { [ ${#pids[@]} -gt 0 ] && kill "${pids[@]}" 2>/dev/null || true; }
trap cleanup EXIT INT TERM

if [ -z "${AVERITOR_OIDC_ISSUER:-}" ]; then
  echo ">> sem OIDC configurado: subindo o login de teste (porta $IDP_PORT)"
  CGO_ENABLED=0 go build -o bin/devidp ./cmd/devidp
  DEVIDP_LISTEN_ADDR="127.0.0.1:$IDP_PORT" DEVIDP_ISSUER="http://127.0.0.1:$IDP_PORT" DEVIDP_PUBLIC_URL="$IDP_PUBLIC_URL" ./bin/devidp &
  pids+=($!)
  export AVERITOR_OIDC_ISSUER="http://127.0.0.1:$IDP_PORT" AVERITOR_OIDC_CLIENT_ID="averitor-dev" AVERITOR_OIDC_CLIENT_SECRET="dev"
  for _ in $(seq 1 50); do
    curl -fs "http://127.0.0.1:$IDP_PORT/.well-known/openid-configuration" >/dev/null 2>&1 && break
    sleep 0.1
  done
fi

export AVERITOR_LISTEN_ADDR="${AVERITOR_LISTEN_ADDR:-127.0.0.1:$PORT}"
export AVERITOR_PUBLIC_URL="${AVERITOR_PUBLIC_URL:-$PUBLIC_URL}"
export AVERITOR_DATA_DIR="${AVERITOR_DATA_DIR:-$DATA}"
export AVERITOR_BOOTSTRAP_ADMIN_EMAIL="${ADMIN_EMAIL:-${AVERITOR_BOOTSTRAP_ADMIN_EMAIL:-admin@example.com}}"
export AVERITOR_SECRET_KEY="${AVERITOR_SECRET_KEY:-$(cat "$DATA/secret.key")}"

echo ">> Averitor em $AVERITOR_PUBLIC_URL (admin: $AVERITOR_BOOTSTRAP_ADMIN_EMAIL, dados em $AVERITOR_DATA_DIR)"
./bin/averitor
