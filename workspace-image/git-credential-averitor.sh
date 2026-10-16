#!/bin/sh
# Credential helper do git no ambiente de edição: entrega o token do Gitea da pessoa que detém o editor (gravado pelo
# Averitor em ~/.averitor/git-token). Só responde ao servidor do repositório do app (~/.averitor/git-host); a outros
# servidores não entrega nada, para o token não vazar.
[ "$1" = get ] || exit 0

want=$(cat "${HOME:-/home/averitor}/.averitor/git-host" 2>/dev/null)
host=
while IFS='=' read -r key value; do
  [ -n "$key" ] || break
  [ "$key" = host ] && host=$value
done
[ -n "$want" ] && [ "$host" = "$want" ] || exit 0

token_file="${HOME:-/home/averitor}/.averitor/git-token"
if [ -s "$token_file" ]; then
  printf 'username=averitor\npassword=%s\n' "$(cat "$token_file")"
else
  echo "Averitor: sem credencial do Gitea para enviar alterações. Saia e entre de novo no Averitor e reabra o editor." >&2
fi
