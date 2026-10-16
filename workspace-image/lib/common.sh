#!/bin/bash
# Preparo do ambiente que não depende do agente de código: pastas, credencial do git, repositório e dependências Python do
# app (contracts/workspace-runtime.md, seção 5). Carregado ("source") pelos entrypoints de cada agente, que já rodam com
# "set -euo pipefail".

APP="${AVERITOR_APP:?AVERITOR_APP não definido}"
REPO_URL="${AVERITOR_REPO_URL:?AVERITOR_REPO_URL não definido}"
# branch padrão do repositório (um que já existia pode usar master ou outra)
BRANCH="${AVERITOR_REPO_BRANCH:-main}"
LOCALE="${AVERITOR_LOCALE:-pt-BR}"
HOME_DIR="${HOME:-/home/averitor}"
WORKDIR="$HOME_DIR/$APP"
GIT=/usr/bin/git
# um servidor git inalcançável não pode segurar a abertura do editor nem o terminal por minutos
export GIT_SSH_COMMAND="ssh -o ConnectTimeout=15 -o BatchMode=yes -o ServerAliveInterval=10 -o ServerAliveCountMax=3"

# Etapa da ligação (repo, agent), que o Averitor lê em ~/.averitor/boot.step para mostrar o andamento a quem espera.
averitor_step() {
  mkdir -p "$HOME_DIR/.averitor" && echo "$1" > "$HOME_DIR/.averitor/boot.step" || true
}

# Ambientes criados quando o usuário era "craftero" (home /home/craftero): traz o estado de ~/.craftero e troca o caminho
# antigo nos históricos (JSON e bancos SQLite do Zoo Code e do OpenCode) e no git; sem isso o histórico fica preso à pasta
# antiga e não aparece. Roda uma vez por ambiente, antes de o editor ou o agente abrirem (eles regravam esses arquivos).
averitor_migrate_legacy_home() {
  local old=/home/craftero marker="$HOME_DIR/.averitor/.legacy-home-migrated-v2" f
  [ -e "$marker" ] && return 0
  if [ -d "$HOME_DIR/.craftero" ]; then
    cp -an "$HOME_DIR/.craftero/." "$HOME_DIR/.averitor/" 2>/dev/null && rm -rf "$HOME_DIR/.craftero" || true
  fi
  for f in "$HOME_DIR/.gitconfig" $(grep -rlsF "$old" \
      "$HOME_DIR/.local/share/code-server/User/globalStorage" "$HOME_DIR/.local/share/opencode" \
      --include='*.json' 2>/dev/null || true); do
    sed -i "s#$old#$HOME_DIR#g" "$f" 2>/dev/null || true
  done
  python3 - "$old" "$HOME_DIR" "$HOME_DIR/.local/share/code-server/User/globalStorage/state.vscdb" \
      $(find "$HOME_DIR/.local/share/opencode" -maxdepth 3 -name '*.db' 2>/dev/null) <<'PY' || true
import os, sqlite3, sys
old, new = sys.argv[1], sys.argv[2]
for db in sys.argv[3:]:
    if not os.path.isfile(db):
        continue
    try:
        c = sqlite3.connect(db, timeout=10)
        tables = [r[0] for r in c.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")]
        for t in tables:
            for col, typ in [(r[1], (r[2] or "").upper()) for r in c.execute('PRAGMA table_info("%s")' % t)]:
                if typ and not any(k in typ for k in ("CHAR", "TEXT", "CLOB", "BLOB")):
                    continue
                try:
                    c.execute('UPDATE OR IGNORE "%s" SET "%s" = replace(CAST("%s" AS TEXT), ?, ?) WHERE CAST("%s" AS TEXT) LIKE ?' % (t, col, col, col), (old, new, "%" + old + "%"))
                except sqlite3.Error:
                    pass
        c.commit()
        c.close()
    except sqlite3.Error:
        pass
PY
  touch "$marker" || true
}

# 1. diretórios necessários (idempotente)
averitor_prepare_dirs() {
  mkdir -p "$HOME_DIR/.averitor" "$HOME_DIR/.ssh" "$WORKDIR"
  averitor_migrate_legacy_home
  chmod 700 "$HOME_DIR/.ssh"
  # terminais interativos não leem BASH_ENV: carregam o mesmo arquivo pelo .bashrc
  grep -qs 'averitor/apt-env.sh' "$HOME_DIR/.bashrc" 2>/dev/null \
    || echo '[ -f /usr/local/lib/averitor/apt-env.sh ] && . /usr/local/lib/averitor/apt-env.sh' >> "$HOME_DIR/.bashrc"
}

# 2. credencial de escrita do repositório: token HTTPS de quem usa o editor ou chave de implantação, se ainda não existir
averitor_setup_git_auth() {
  CRED_HELPER=/usr/local/bin/git-credential-averitor
  if [ -n "${AVERITOR_GIT_HTTPS_URL:-}" ]; then
    # git por HTTPS com o token de quem usa o editor (o Averitor o grava em ~/.averitor/git-token); sem chave SSH do app
    REPO_URL="$AVERITOR_GIT_HTTPS_URL"
    printf '%s\n' "$REPO_URL" | sed -E 's#^https?://([^/]+)/.*#\1#' > "$HOME_DIR/.averitor/git-host"
    rm -f "$HOME_DIR/.ssh/id_ed25519"
    $GIT config --global --replace-all credential.helper "$CRED_HELPER"
  else
    rm -f "$HOME_DIR/.averitor/git-host" "$HOME_DIR/.averitor/git-token"
    $GIT config --global --unset credential.helper "$CRED_HELPER" 2>/dev/null || true
    if [ -f /run/averitor/deploy-key ] && ! cmp -s /run/averitor/deploy-key "$HOME_DIR/.ssh/id_ed25519"; then
      install -m 600 /run/averitor/deploy-key "$HOME_DIR/.ssh/id_ed25519" # a chave do Averitor vale sobre a gravada antes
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
averitor_sync_repo() {
  if [ ! -d "$WORKDIR/.git" ]; then
    $GIT -C "$WORKDIR" init -q -b "$BRANCH"
    $GIT -C "$WORKDIR" remote add origin "$REPO_URL"
  fi
  # a pasta persiste entre execuções: mantém o origin igual ao endereço atual do app (pode ter mudado na conexão)
  $GIT -C "$WORKDIR" remote set-url origin "$REPO_URL"
  if ! $GIT -C "$WORKDIR" rev-parse -q --verify HEAD >/dev/null 2>&1; then
    if timeout 90 $GIT -C "$WORKDIR" fetch -q origin "$BRANCH" 2> "$HOME_DIR/.averitor/repo-sync.log"; then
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
      cat "$HOME_DIR/.averitor/repo-sync.log" >&2 || true
    fi
  fi
  # o AGENTS.md vem da Receita e nunca é commitado
  mkdir -p "$WORKDIR/.git/info"
  grep -qxF 'AGENTS.md' "$WORKDIR/.git/info/exclude" 2>/dev/null || echo 'AGENTS.md' >> "$WORKDIR/.git/info/exclude"
}

# 4c. dependências Python do app: instala o requirements.txt do repositório em segundo plano, sem atrasar o agente.
# Só reinstala quando o arquivo muda (o hash fica em ~/.averitor); os pacotes ficam em ~/.local, que persiste.
# O andamento fica em ~/.averitor/deps.status (installing, done ou failed) e a saída do pip em deps.log.
averitor_install_pip() {
  local req="$WORKDIR/requirements.txt" sum deps_dir="$HOME_DIR/.averitor"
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
averitor_install_npm() {
  local pkg="$WORKDIR/package.json" sum deps_dir="$HOME_DIR/.averitor"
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

averitor_install_deps() {
  averitor_install_pip
  averitor_install_npm
}

# 4d. pacotes do sistema pedidos no apt.txt (averitor-apt, sem root) e, depois, as dependências Python: as bibliotecas
# do sistema precisam estar no lugar antes do pip e do app. Em segundo plano, como a instalação do pip.
averitor_install_all() {
  if command -v averitor-apt >/dev/null 2>&1; then (cd "$WORKDIR" && averitor-apt sync) || true; fi
  if [ -f /usr/local/lib/averitor/apt-env.sh ]; then . /usr/local/lib/averitor/apt-env.sh; fi
  averitor_install_deps
}

# Passos 1 a 3 na ordem de sempre.
averitor_prepare_repo() {
  averitor_step repo
  averitor_prepare_dirs
  averitor_setup_git_auth
  averitor_sync_repo
}
