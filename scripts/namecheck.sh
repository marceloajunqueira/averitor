#!/usr/bin/env bash
# Verifica se NOME.com (RDAP da Verisign) e github.com/NOME estão livres.
# Uso: scripts/namecheck.sh [nome ...]   (sem argumentos, usa a lista padrão)
#      scripts/namecheck.sh -f arquivo.txt   (um nome por linha)
# Saída: LIVRE, OCUPADO ou ? (erro/limite de requisições). Só imprime ao final os que estão livres nos dois.
set -u

DEFAULT_NAMES=(
  mano faber atelier tessera pronto brota crea appora makeo lumio nuvia
  veritas nexa auxo cohera orbia corvia axiom solvia intera vanta
  kraftum craftor craftia kraftel kraftex craftis krafi kraffo
  kraftova kraftari kraftiva kraftelo craftaly kraftuo krafeo krafina crafora krafano
  kraftopus artecraft fabrikraft
  creavis manuvis fabravis opusvis kreaft artifex corpofaber opificio kratelia
)

if [[ "${1:-}" == "-f" ]]; then
  mapfile -t NAMES < "${2:?informe o arquivo}"
elif [[ $# -gt 0 ]]; then
  NAMES=("$@")
else
  NAMES=("${DEFAULT_NAMES[@]}")
fi

status() { # url -> código HTTP (000 em falha de rede); repete uma vez em caso de limite
  local code
  code="$(curl -s -o /dev/null -m 10 -w '%{http_code}' -A 'namecheck/1.0' "$1" || true)"
  if [[ "$code" == 429 || "$code" == 000 || "$code" == 5* ]]; then
    sleep 8
    code="$(curl -s -o /dev/null -m 10 -w '%{http_code}' -A 'namecheck/1.0' "$1" || true)"
  fi
  echo "$code"
}

label() { # código -> LIVRE|OCUPADO|?
  case "$1" in
    404) echo LIVRE ;;
    200 | 301 | 302) echo OCUPADO ;;
    *) echo "?" ;;
  esac
}

free_both=()
printf '%-16s %-9s %-9s\n' NOME ".COM" GITHUB
for raw in "${NAMES[@]}"; do
  n="$(echo "$raw" | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]')"
  [[ -z "$n" ]] && continue
  com="$(label "$(status "https://rdap.verisign.com/com/v1/domain/${n}.com")")"
  gh="$(label "$(status "https://github.com/${n}")")"
  printf '%-16s %-9s %-9s\n' "$n" "$com" "$gh"
  [[ "$com" == LIVRE && "$gh" == LIVRE ]] && free_both+=("$n")
  sleep 0.3
done

echo
echo "Livres em .com e GitHub: ${free_both[*]:-nenhum}"
