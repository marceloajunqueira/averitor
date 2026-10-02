#!/bin/sh
# Verifica que os apps publicados continuam no ar com o Craftero parado (SC-013, FR-027, FR-034b/c).
# Uso: scripts/decoupling-check.sh <nome-do-contêiner-do-craftero> <url-do-app> [<url-do-app>...]
# Para o contêiner do Craftero, consulta cada endereço e o religa ao fim, mesmo se algo falhar.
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
for url in "$@"; do
  code=$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 15 "$url" || echo 000)
  case "$code" in
    2*|3*) echo "ok   $url ($code)" ;;
    *) echo "FALHA $url ($code)"; fail=1 ;;
  esac
done
exit "$fail"
