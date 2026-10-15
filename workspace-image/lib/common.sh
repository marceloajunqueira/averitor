#!/bin/bash
# Preparo do ambiente que não depende do agente de código: pastas, credencial do git, repositório e dependências Python do
# app (contracts/workspace-runtime.md, seção 5). Carregado ("source") pelos entrypoints de cada agente, que já rodam com
# "set -euo pipefail".

APP="${CRAFTERO_APP:?CRAFTERO_APP não definido}"
REPO_URL="${CRAFTERO_REPO_URL:?CRAFTERO_REPO_URL não definido}"
# branch padrão do repositório (um que já existia pode usar master ou outra)
BRANCH="${CRAFTERO_REPO_BRANCH:-main}"
LOCALE="${CRAFTERO_LOCALE:-pt-BR}"
HOME_DIR="${HOME:-/home/craftero}"
WORKDIR="$HOME_DIR/$APP"
GIT=/usr/bin/git
# um servidor git inalcançável não pode segurar a abertura do editor nem o terminal por minutos
export GIT_SSH_COMMAND="ssh -o ConnectTimeout=15 -o BatchMode=yes -o ServerAliveInterval=10 -o ServerAliveCountMax=3"

# Etapa da ligação (repo, agent), que o Craftero lê em ~/.craftero/boot.step para mostrar o andamento a quem espera.
craftero_step() {
  mkdir -p "$HOME_DIR/.craftero" && echo "$1" > "$HOME_DIR/.craftero/boot.step" || true
}

# 1. diretórios necessários (idempotente)
craftero_prepare_dirs() {
  mkdir -p "$HOME_DIR/.craftero" "$HOME_DIR/.ssh" "$WORKDIR"
  chmod 700 "$HOME_DIR/.ssh"
  # terminais interativos não leem BASH_ENV: carregam o mesmo arquivo pelo .bashrc
  grep -qs 'craftero/apt-env.sh' "$HOME_DIR/.bashrc" 2>/dev/null \
    || echo '[ -f /usr/local/lib/craftero/apt-env.sh ] && . /usr/local/lib/craftero/apt-env.sh' >> "$HOME_DIR/.bashrc"
}

# 2. credencial de escrita do repositório: token HTTPS de quem usa o editor ou chave de implantação, se ainda não existir
craftero_setup_git_auth() {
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
    if [ -f /run/craftero/deploy-key ] && ! cmp -s /run/craftero/deploy-key "$HOME_DIR/.ssh/id_ed25519"; then
      install -m 600 /run/craftero/deploy-key "$HOME_DIR/.ssh/id_ed25519" # a chave do Craftero vale sobre a gravada antes
    fi
  fi
  if ! grep -q ConnectTimeout "$HOME_DIR/.ssh/config" 2>/dev/null; then
    cat > "$HOME_DIR/.ssh/config" <<'SSHCFG'
Host *
  IdentityFile ~/.ssh/id_ed25519
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
  ConnectTimeout 15
SSHCFG
    chmod 600 "$HOME_DIR/.ssh/config"
  fi
}

# 3. repositório na primeira vez: init + fetch + checkout (não usa "git clone", que falharia porque o
#    AGENTS.md montado já existe na pasta)
craftero_sync_repo() {
  if [ ! -d "$WORKDIR/.git" ]; then
    $GIT -C "$WORKDIR" init -q -b "$BRANCH"
    $GIT -C "$WORKDIR" remote add origin "$REPO_URL"
  fi
  # a pasta persiste entre execuções: mantém o origin igual ao endereço atual do app (pode ter mudado na conexão)
  $GIT -C "$WORKDIR" remote set-url origin "$REPO_URL"
  if ! $GIT -C "$WORKDIR" rev-parse -q --verify HEAD >/dev/null 2>&1; then
    if timeout 90 $GIT -C "$WORKDIR" fetch -q origin "$BRANCH" 2> "$HOME_DIR/.craftero/repo-sync.log"; then
      # uma pasta iniciada antes pode ter a branch vazia com outro nome
      $GIT -C "$WORKDIR" symbolic-ref HEAD "refs/heads/$BRANCH"
      $GIT -C "$WORKDIR" reset -q --mixed "origin/$BRANCH"
      # se o repositório rastreia AGENTS.md, o arquivo montado não pode ser sobrescrito
      if $GIT -C "$WORKDIR" ls-files --error-unmatch AGENTS.md >/dev/null 2>&1; then
        $GIT -C "$WORKDIR" update-index --skip-worktree AGENTS.md
      fi
      $GIT -C "$WORKDIR" checkout-index -a -f -q
      $GIT -C "$WORKDIR" branch -q --set-upstream-to="origin/$BRANCH" "$BRANCH" || true
    else
      echo "aviso: não foi possível obter o repositório (branch $BRANCH) agora; tente reiniciar o ambiente" >&2
      cat "$HOME_DIR/.craftero/repo-sync.log" >&2 || true
    fi
  fi
  # o AGENTS.md vem da Receita e nunca é commitado
  mkdir -p "$WORKDIR/.git/info"
  grep -qxF 'AGENTS.md' "$WORKDIR/.git/info/exclude" 2>/dev/null || echo 'AGENTS.md' >> "$WORKDIR/.git/info/exclude"
}

# 4c. dependências Python do app: instala o requirements.txt do repositório em segundo plano, sem atrasar o agente.
# Só reinstala quando o arquivo muda (o hash fica em ~/.craftero); os pacotes ficam em ~/.local, que persiste.
# O andamento fica em ~/.craftero/deps.status (installing, done ou failed) e a saída do pip em deps.log.
craftero_install_pip() {
  local req="$WORKDIR/requirements.txt" sum deps_dir="$HOME_DIR/.craftero"
  if [ ! -f "$req" ]; then rm -f "$deps_dir/deps.status"; return 0; fi
  sum=$(sha256sum "$req" | cut -d' ' -f1)
  if [ "$(cat "$deps_dir/requirements.sha256" 2>/dev/null)" = "$sum" ]; then
    echo done > "$deps_dir/deps.status"
    return 0
  fi
  echo installing > "$deps_dir/deps.status"
  (
    # o lock é o mesmo da prévia, que também instala o requirements.txt antes de iniciar o app
    flock 9
    if [ "$(cat "$deps_dir/requirements.sha256" 2>/dev/null)" = "$sum" ]; then
      echo done > "$deps_dir/deps.status"
    elif timeout 1200 python3 -m pip install --user --no-input -r "$req" > "$deps_dir/deps.log" 2>&1; then
      echo "$sum" > "$deps_dir/requirements.sha256"
      echo done > "$deps_dir/deps.status"
    else
      echo failed > "$deps_dir/deps.status"
    fi
  ) 9> "$deps_dir/deps.lock"
}

# 4c'. dependências Node do app (stack react): roda o npm install do package.json, com o mesmo estado e o mesmo lock do pip.
# Só reinstala quando o package.json ou o package-lock.json muda, ou quando a pasta node_modules sumiu.
craftero_install_npm() {
  local pkg="$WORKDIR/package.json" sum deps_dir="$HOME_DIR/.craftero"
  [ -f "$pkg" ] || return 0
  sum=$(cat "$pkg" "$WORKDIR/package-lock.json" 2>/dev/null | sha256sum | cut -d' ' -f1)
  if [ "$(cat "$deps_dir/package.sha256" 2>/dev/null)" = "$sum" ] && [ -d "$WORKDIR/node_modules" ]; then
    echo done > "$deps_dir/deps.status"
    return 0
  fi
  echo installing > "$deps_dir/deps.status"
  (
    flock 9
    if [ "$(cat "$deps_dir/package.sha256" 2>/dev/null)" = "$sum" ] && [ -d "$WORKDIR/node_modules" ]; then
      echo done > "$deps_dir/deps.status"
    elif (cd "$WORKDIR" && timeout 1200 npm install --no-audit --no-fund --no-progress) > "$deps_dir/deps.log" 2>&1; then
      cat "$pkg" "$WORKDIR/package-lock.json" 2>/dev/null | sha256sum | cut -d' ' -f1 > "$deps_dir/package.sha256"
      echo done > "$deps_dir/deps.status"
    else
      echo failed > "$deps_dir/deps.status"
    fi
  ) 9> "$deps_dir/deps.lock"
}

craftero_install_deps() {
  craftero_install_pip
  craftero_install_npm
}

# 4d. pacotes do sistema pedidos no apt.txt (craftero-apt, sem root) e, depois, as dependências Python: as bibliotecas
# do sistema precisam estar no lugar antes do pip e do app. Em segundo plano, como a instalação do pip.
craftero_install_all() {
  if command -v craftero-apt >/dev/null 2>&1; then (cd "$WORKDIR" && craftero-apt sync) || true; fi
  if [ -f /usr/local/lib/craftero/apt-env.sh ]; then . /usr/local/lib/craftero/apt-env.sh; fi
  craftero_install_deps
}

# Passos 1 a 3 na ordem de sempre.
craftero_prepare_repo() {
  craftero_step repo
  craftero_prepare_dirs
  craftero_setup_git_auth
  craftero_sync_repo
}
