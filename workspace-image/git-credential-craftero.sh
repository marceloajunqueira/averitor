#!/bin/sh
# Credential helper do git no ambiente de edição: entrega o token do Gitea da pessoa que detém o editor (gravado pelo
# Craftero em ~/.craftero/git-token). Só responde ao servidor do repositório do app (~/.craftero/git-host); a outros
# servidores não entrega nada, para o token não vazar.
[ "$1" = get ] || exit 0

want=$(cat "${HOME:-/home/craftero}/.craftero/git-host" 2>/dev/null)
host=
while IFS='=' read -r key value; do
  [ -n "$key" ] || break
  [ "$key" = host ] && host=$value
done
[ -n "$want" ] && [ "$host" = "$want" ] || exit 0

token_file="${HOME:-/home/craftero}/.craftero/git-token"
if [ -s "$token_file" ]; then
  printf 'username=craftero\npassword=%s\n' "$(cat "$token_file")"
else
  echo "Craftero: sem credencial do Gitea para enviar alterações. Saia e entre de novo no Craftero e reabra o editor." >&2
fi
