#!/bin/sh
# Instalado como /usr/local/bin/git. Nos comandos que gravam autoria, usa a identidade da pessoa que
# detém o bloqueio do editor (gravada pelo Averitor em /home/averitor/.averitor/identity), para que o
# histórico registre a pessoa real. Sem o arquivo, cai na identidade do último detentor (o próprio
# arquivo permanece entre sessões) ou na configuração do git.
REAL_GIT=/usr/bin/git
IDENTITY_FILE="${HOME:-/home/averitor}/.averitor/identity"

for arg in "$@"; do
  case "$arg" in
    commit|merge|rebase|cherry-pick|revert|am|pull|tag|stash)
      if [ -r "$IDENTITY_FILE" ]; then
        name=$(sed -n 's/^name=//p' "$IDENTITY_FILE" | head -n 1)
        email=$(sed -n 's/^email=//p' "$IDENTITY_FILE" | head -n 1)
        if [ -n "$name" ] && [ -n "$email" ]; then
          export GIT_AUTHOR_NAME="$name" GIT_AUTHOR_EMAIL="$email"
          export GIT_COMMITTER_NAME="$name" GIT_COMMITTER_EMAIL="$email"
        fi
      fi
      break
      ;;
  esac
done

exec "$REAL_GIT" "$@"
