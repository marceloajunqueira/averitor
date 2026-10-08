#!/bin/sh
# Verifica que os apps publicados continuam no ar com o Craftero parado (SC-013, FR-027, FR-034b/c).
# Uso: scripts/decoupling-check.sh <nome-do-contêiner-do-craftero> <alvo> [<alvo>...]
# Cada alvo é "URL" (app público: espera 2xx ou 3xx) ou "URL@nome=valor" (app protegido, com o cookie de sessão do gateway
# obtido antes de parar o Craftero: espera 2xx). Só o contêiner do Craftero é parado; o gateway continua no ar (FR-032).
# Religa o Craftero ao fim, mesmo se algo falhar.
set -eu

if [ "$#" -lt 2 ]; then
  echo "uso: $0 <contêiner-do-craftero> <url-do-app>..." >&2
  exit 2
fi
container="$1"
shift

restart() { docker start "$container" >/dev/null 2>&1 || true; }
trap restart EXIT

docker stop "$container" >/dev/null
echo "Craftero parado; consultando os apps publicados..."

fail=0
for target in "$@"; do
  case "$target" in
    *@*=*)
      url="${target%@*}"; cookie="${target##*@}"
      code=$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 15 -H "Cookie: $cookie" "$url" || echo 000)
      case "$code" in
        2*) echo "ok   $url ($code, com sessão)" ;;
        *) echo "FALHA $url ($code, com sessão)"; fail=1 ;;
      esac ;;
    *)
      url="$target"
      code=$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 15 "$url" || echo 000)
      case "$code" in
        2*|3*) echo "ok   $url ($code)" ;;
        *) echo "FALHA $url ($code)"; fail=1 ;;
      esac ;;
  esac
done
exit "$fail"
