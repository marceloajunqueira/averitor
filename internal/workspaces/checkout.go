package workspaces

import (
	"context"
	"log/slog"
	"time"

	"github.com/averitor/averitor/internal/apps"
)

const checkoutTimeout = 3 * time.Minute

// sshCommand limita o tempo do SSH do git: um servidor inalcançável não pode travar uma ação por minutos.
const sshCommand = "ssh -o ConnectTimeout=15 -o BatchMode=yes -o ServerAliveInterval=10 -o ServerAliveCountMax=3"

// O entrypoint obtém o repositório assim que o ambiente sobe, antes de o Averitor gravar o token de git da pessoa (HTTPS):
// em um repositório privado que já existe o fetch falha e a pasta fica vazia. Esta etapa repete o checkout inicial
// depois que o token está lá; sem efeito se o repositório já tem commits.
const checkoutScript = `cd "$1" 2>/dev/null && [ -d .git ] || exit 0
export GIT_TERMINAL_PROMPT=0
export GIT_SSH_COMMAND="$3"
i=0
while [ "$(cat "$HOME/.averitor/boot.step" 2>/dev/null)" = repo ] && [ "$i" -lt 90 ]; do sleep 1; i=$((i+1)); done
git rev-parse -q --verify HEAD >/dev/null 2>&1 && exit 0
git fetch -q origin "$2" || exit 1
git symbolic-ref HEAD "refs/heads/$2"
git reset -q --mixed "origin/$2"
if git ls-files --error-unmatch AGENTS.md >/dev/null 2>&1; then git update-index --skip-worktree AGENTS.md; fi
git checkout-index -a -f -q
git branch -q --set-upstream-to="origin/$2" "$2" || true
# o código chegou depois do início do ambiente, que não achou o requirements.txt: instala as dependências agora, soltas deste comando
setsid sh -c "$4" >/dev/null 2>&1 </dev/null &`

// ensureCheckout roda em segundo plano para não atrasar a abertura do editor; uma execução por app de cada vez.
func (s *Service) ensureCheckout(app *apps.App) {
	s.gitMu.Lock()
	if s.checking == nil {
		s.checking = map[string]bool{}
	}
	if s.checking[app.ID] {
		s.gitMu.Unlock()
		return
	}
	s.checking[app.ID] = true
	s.gitMu.Unlock()
	go func() {
		defer func() {
			s.gitMu.Lock()
			delete(s.checking, app.ID)
			s.gitMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), checkoutTimeout)
		defer cancel()
		args := []string{"sh", "-c", checkoutScript, "sh", craftHome + "/" + app.Name, branchOf(app), sshCommand, depsScript}
		if _, err := s.Runtime.ExecOutput(ctx, app.ID, "", args, nil); err != nil {
			slog.Warn("não foi possível obter o repositório no ambiente", "app", app.Name, "err", err)
		}
	}()
}
