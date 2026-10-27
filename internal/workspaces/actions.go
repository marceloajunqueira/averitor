package workspaces

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/i18n"
	"github.com/averitor/averitor/internal/prompts"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/users"
)

// Erros das ações da barra do editor (todos viram códigos estáveis da API).
var (
	ErrNotRunning      = &codedError{http.StatusServiceUnavailable, "workspace.not_running", "o ambiente está em pausa"}
	ErrNotOpen         = &codedError{http.StatusConflict, "workspace.not_open", "abra o ambiente antes"}
	ErrRepoConflict    = &codedError{http.StatusConflict, "repo.conflict", "o repositório avançou; o trabalho ficou no commit local"}
	ErrRepoUnreachable = &codedError{http.StatusBadGateway, "repo.unreachable", "não foi possível falar com o repositório"}
)

// Resultados de Save (valem também no arquivo last-save.txt, que a IA lê).
const (
	SavePushed      = "pushed"
	SaveNothing     = "nothing"
	SaveConflict    = "conflict"
	SaveUnreachable = "unreachable"
)

// Estados de Preview.
const (
	PreviewStarting     = "starting"
	PreviewRunning      = "running"
	PreviewUnconfigured = "unconfigured"
	PreviewFailed       = "failed"
	PreviewStopped      = "stopped"
	PreviewLocalOnly    = "local_only" // o app roda, mas escuta só em localhost e o Averitor não o alcança
)

const (
	craftHome        = "/home/averitor"
	lastSaveFile     = craftHome + "/.averitor/last-save.txt"
	pubErrorFile     = craftHome + "/.averitor/last-publication-error.txt"
	agentNoticeFile  = craftHome + "/.averitor/agent-notice.txt"
	previewPIDFile   = craftHome + "/.averitor/preview.pid"
	previewLogFile   = craftHome + "/.averitor/preview.log"
	previewTimeout   = 60 * time.Second
	maxChangedShown  = 200
	publicationError = 4000 // caracteres do fim do log gravados para a IA
)

var noticeCode = regexp.MustCompile(`^[a-z_]{1,40}$`)

// FileChange é um arquivo diferente de origin/main.
type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added, modified ou deleted
}

// Changes é o resumo do que falta salvar no repositório.
type Changes struct {
	Files []FileChange `json:"files"`
	Count int          `json:"count"`
	Ahead int          `json:"ahead"`
	// Commits são os assuntos dos commits locais ainda não enviados (do mais recente ao mais antigo, até maxSummary) e
	// Loose diz se há alterações sem commit, que o botão de publicar salva em mais um commit.
	Commits []string `json:"commits"`
	Loose   bool     `json:"loose"`
	Notice  string   `json:"notice"`
}

// SaveResult é o resultado de Save.
type SaveResult struct {
	Result string `json:"result"`
	// Commits é quantos commits foram enviados e Summary, os assuntos deles (do mais recente ao mais antigo, até maxSummary).
	Commits int      `json:"commits,omitempty"`
	Summary []string `json:"summary,omitempty"`
	Commit  string   `json:"commit,omitempty"`
}

// PreviewResult é o estado do app da prévia. Step detalha o andamento: deps (instalando as dependências) ou deps_failed.
type PreviewResult struct {
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
	Step  string `json:"step,omitempty"`
	// Detail é o fim do log do pip quando a instalação das dependências falhou.
	Detail string `json:"detail,omitempty"`
}

// depsScript instala o que o app pede antes de a prévia subir: os pacotes do sistema do apt.txt (averitor-apt, sem root), o
// requirements.txt (pip) e o package.json (npm), só se mudaram desde a última instalação. O lock evita duas instalações ao
// mesmo tempo (a do início do ambiente usa os mesmos arquivos de estado).
const depsScript = `dir="$HOME/.averitor"; req="$PWD/requirements.txt"
if command -v averitor-apt >/dev/null 2>&1; then averitor-apt sync || true; fi
if [ -f /usr/local/lib/averitor/apt-env.sh ]; then . /usr/local/lib/averitor/apt-env.sh; fi
if [ -f "$req" ]; then
  sum=$(sha256sum "$req" | cut -d' ' -f1)
  if [ "$(cat "$dir/requirements.sha256" 2>/dev/null)" != "$sum" ]; then
    (
      flock 9
      if [ "$(cat "$dir/requirements.sha256" 2>/dev/null)" != "$sum" ]; then
        echo installing > "$dir/deps.status"
        if timeout 1200 python3 -m pip install --user --no-input -r "$req" > "$dir/deps.log" 2>&1; then
          echo "$sum" > "$dir/requirements.sha256"; echo done > "$dir/deps.status"
        else
          echo failed > "$dir/deps.status"
        fi
      fi
    ) 9>"$dir/deps.lock"
  fi
fi
if [ -f "$PWD/package.json" ]; then
  nsum=$(cat "$PWD/package.json" "$PWD/package-lock.json" 2>/dev/null | sha256sum | cut -d' ' -f1)
  if [ "$(cat "$dir/package.sha256" 2>/dev/null)" != "$nsum" ] || [ ! -d "$PWD/node_modules" ]; then
    (
      flock 9
      if [ "$(cat "$dir/package.sha256" 2>/dev/null)" != "$nsum" ] || [ ! -d "$PWD/node_modules" ]; then
        echo installing > "$dir/deps.status"
        if timeout 1200 npm install --no-audit --no-fund --no-progress > "$dir/deps.log" 2>&1; then
          cat "$PWD/package.json" "$PWD/package-lock.json" 2>/dev/null | sha256sum | cut -d' ' -f1 > "$dir/package.sha256"; echo done > "$dir/deps.status"
        else
          echo failed > "$dir/deps.status"
        fi
      fi
    ) 9>"$dir/deps.lock"
  fi
fi`

// depsStale diz se o requirements.txt, o package.json ou o apt.txt da pasta do app mudou, ou nunca foi instalado, desde a última instalação.
func (s *Service) depsStale(ctx context.Context, appID, dir string) bool {
	const script = `cd "$1" 2>/dev/null || exit 1
stale=1
if [ -f requirements.txt ]; then
  sum=$(sha256sum requirements.txt | cut -d' ' -f1)
  [ "$(cat "$HOME/.averitor/requirements.sha256" 2>/dev/null)" != "$sum" ] && stale=0
fi
if [ -f package.json ]; then
  sum=$(cat package.json package-lock.json 2>/dev/null | sha256sum | cut -d' ' -f1)
  if [ "$(cat "$HOME/.averitor/package.sha256" 2>/dev/null)" != "$sum" ] || [ ! -d node_modules ]; then stale=0; fi
fi
if [ -f apt.txt ]; then
  sum=$(sha256sum apt.txt | cut -d' ' -f1)
  [ "$(cat "$HOME/.averitor/apt.sha256" 2>/dev/null)" != "$sum" ] && stale=0
fi
exit $stale`
	_, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"sh", "-c", script, "sh", dir}, nil)
	return err == nil
}

// depsState diz como vai a instalação das dependências do app, pacotes do sistema e Python (installing, done ou failed);
// vazio se não há informação.
func (s *Service) depsState(ctx context.Context, appID string) string {
	out, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"sh", "-c", `cat "$HOME/.averitor/deps.status" "$HOME/.averitor/apt.status" 2>/dev/null; true`}, nil)
	if err != nil {
		return ""
	}
	state := ""
	for _, line := range strings.Fields(out) {
		switch {
		case line == "installing":
			return line
		case line == "failed" || state == "":
			state = line
		}
	}
	return state
}

// previewWaiting é a resposta enquanto o app sobe, dizendo se o que falta é a instalação das dependências.
func (s *Service) previewWaiting(ctx context.Context, appID string) *PreviewResult {
	res := &PreviewResult{State: PreviewStarting}
	if s.depsState(ctx, appID) == "installing" {
		res.Step = "deps"
	}
	return res
}

// previewFailed é a resposta quando o app não subiu a tempo; a instalação ainda em andamento não conta como falha.
func (s *Service) previewFailed(ctx context.Context, appID string) *PreviewResult {
	switch s.depsState(ctx, appID) {
	case "installing":
		return &PreviewResult{State: PreviewStarting, Step: "deps"}
	case "failed":
		return &PreviewResult{State: PreviewFailed, Step: "deps_failed", Detail: s.depsLogTail(ctx, appID)}
	}
	return &PreviewResult{State: PreviewFailed}
}

// depsLogTail devolve o fim do log de quem falhou, o apt ou o pip (sem segredos conhecidos), para a pessoa ver o motivo.
func (s *Service) depsLogTail(ctx context.Context, appID string) string {
	const script = `for k in apt deps; do
  if [ "$(cat "$HOME/.averitor/$k.status" 2>/dev/null)" = failed ]; then tail -n 12 "$HOME/.averitor/$k.log" 2>/dev/null; fi
done; true`
	out, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"sh", "-c", script}, nil)
	if err != nil {
		return ""
	}
	tail := []rune(strings.TrimSpace(providers.Redact(out)))
	if len(tail) > 1500 {
		tail = tail[len(tail)-1500:]
	}
	return string(tail)
}

func (s *Service) language(ctx context.Context, orgID string) string {
	if s.Settings != nil {
		if st, err := s.Settings.Get(ctx, orgID); err == nil {
			return st.Language
		}
	}
	return i18n.Default
}

// languageFor devolve o idioma preferido da pessoa; sem preferência válida, o padrão da instalação.
func (s *Service) languageFor(ctx context.Context, orgID, pref string) string {
	if i18n.Valid(pref) {
		return pref
	}
	return s.language(ctx, orgID)
}

// brandFor devolve a marca da empresa quando a versão da Receita pede a identidade visual; sem marca disponível, nil.
func (s *Service) brandFor(ctx context.Context, orgID string, ver *recipes.Version) *prompts.Brand {
	if !ver.VisualIdentity || s.Brand == nil {
		return nil
	}
	b, err := s.Brand.PromptBrand(ctx, orgID)
	if err != nil {
		return nil
	}
	return b
}

// editing confere o que as ações da barra exigem: acesso ao app, ambiente ligado e o bloqueio de edição com a pessoa.
func (s *Service) editing(ctx context.Context, u *users.User, appID string) (*apps.App, *apps.Workspace, error) {
	app, err := s.Apps.Get(ctx, u.OrgID, appID)
	if err != nil {
		return nil, nil, err
	}
	ok, err := s.CanAccess(ctx, u, app)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, ErrNoAccess
	}
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return nil, nil, err
	}
	if ws.State != apps.StateRunning {
		return nil, nil, ErrNotRunning
	}
	holder, err := s.Lock.Current(ctx, ws.ID)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case holder == nil:
		return nil, nil, ErrNotOpen
	case holder.UserID != u.ID:
		return nil, nil, &ErrInUse{Holder: *holder}
	}
	return app, ws, nil
}

// git roda o git no repositório do app como o usuário do ambiente; os argumentos vão em lista, sem shell.
func (s *Service) git(ctx context.Context, app *apps.App, args ...string) (string, error) {
	cmd := append([]string{"git", "-c", "core.sshCommand=" + sshCommand, "-C", craftHome + "/" + app.Name}, args...)
	return s.Runtime.ExecOutput(ctx, app.ID, "", cmd, nil)
}

// writeEnvFile grava (ou, com content vazio, remove) um arquivo em ~/.averitor do ambiente; o conteúdo vai por stdin.
func (s *Service) writeEnvFile(ctx context.Context, appID, path, content string) error {
	if content == "" {
		_, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"rm", "-f", path}, nil)
		return err
	}
	_, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"tee", path}, []byte(content))
	return err
}

func statusOf(code byte) string {
	switch code {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	}
	return "modified"
}

// Changes compara o ambiente com origin/main: arquivos alterados (inclusive novos), commits ainda não enviados e o
// aviso do agente (agent-notice.txt). Não lê o conteúdo dos arquivos.
func (s *Service) Changes(ctx context.Context, u *users.User, appID string) (*Changes, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	out := s.changedFiles(ctx, app)
	if notice, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"cat", agentNoticeFile}, nil); err == nil {
		if code := strings.TrimSpace(notice); noticeCode.MatchString(code) {
			out.Notice = code
		}
	}
	return out, nil
}

// changedFiles lista o que difere de origin/main (arquivos alterados e novos, commits à frente), sem ler conteúdo.
func (s *Service) changedFiles(ctx context.Context, app *apps.App) *Changes {
	out := &Changes{Files: []FileChange{}, Commits: []string{}}
	seen := map[string]bool{}
	add := func(path, status string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		out.Count++
		if len(out.Files) < maxChangedShown {
			out.Files = append(out.Files, FileChange{Path: path, Status: status})
		}
	}
	if diff, err := s.git(ctx, app, "diff", "--name-status", "--no-renames", "-z", "origin/"+branchOf(app)); err == nil {
		parts := strings.Split(diff, "\x00")
		for i := 0; i+1 < len(parts); i += 2 {
			if parts[i] != "" {
				add(parts[i+1], statusOf(parts[i][0]))
			}
		}
	}
	if untracked, err := s.git(ctx, app, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		for _, p := range strings.Split(untracked, "\x00") {
			add(p, "added")
		}
	}
	if n, subjects := s.pendingCommits(ctx, app, branchOf(app)); n > 0 {
		out.Ahead, out.Commits = n, subjects
	}
	if status, err := s.git(ctx, app, "status", "--porcelain", "-z"); err == nil {
		out.Loose = strings.TrimSpace(status) != ""
	}
	return out
}

func pathsOf(files []FileChange, max int) []string {
	var out []string
	for i, f := range files {
		if i == max {
			break
		}
		out = append(out, f.Path)
	}
	return out
}

// maxCommitFiles limita quantos arquivos o corpo do commit lista; o resumo do assunto sempre conta todos.
const maxCommitFiles = 100

// maxSummary limita os assuntos de commit guardados no resumo de um envio.
const maxSummary = 50

// parseNameStatus lê a saída de "git diff --name-status --no-renames -z" (par status, caminho).
func parseNameStatus(out string) []FileChange {
	var list []FileChange
	parts := strings.Split(out, "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		if parts[i] != "" {
			list = append(list, FileChange{Path: parts[i+1], Status: statusOf(parts[i][0])})
		}
	}
	return list
}

// commitMessage descreve o que mudou desde o último envio: o assunto traz as contagens e o corpo lista os arquivos
// (A = novo, M = alterado, D = removido).
func commitMessage(lang string, changes []FileChange) (subject, body string) {
	counts := map[string]int{}
	for _, c := range changes {
		counts[c.Status]++
	}
	subject = i18n.T(lang, "commit.message", nil) + ": " + i18n.T(lang, "commit.summary", map[string]string{
		"count":    strconv.Itoa(len(changes)),
		"added":    strconv.Itoa(counts["added"]),
		"modified": strconv.Itoa(counts["modified"]),
		"deleted":  strconv.Itoa(counts["deleted"]),
	})
	letter := map[string]string{"added": "A", "modified": "M", "deleted": "D"}
	var b strings.Builder
	for i, c := range changes {
		if i == maxCommitFiles {
			b.WriteString(i18n.T(lang, "commit.more", map[string]string{"count": strconv.Itoa(len(changes) - maxCommitFiles)}))
			b.WriteString("\n")
			break
		}
		b.WriteString(letter[c.Status] + " " + c.Path + "\n")
	}
	return subject, strings.TrimRight(b.String(), "\n")
}

// pendingCommits conta os commits locais ainda não enviados e devolve os assuntos deles, do mais recente ao mais antigo.
func (s *Service) pendingCommits(ctx context.Context, app *apps.App, branch string) (int, []string) {
	out, err := s.git(ctx, app, "log", "--format=%s", "-z", "origin/"+branch+"..HEAD")
	if err != nil {
		return 0, nil
	}
	var all []string
	for _, subj := range strings.Split(out, "\x00") {
		if subj = strings.TrimSpace(subj); subj != "" {
			all = append(all, subj)
		}
	}
	if len(all) > maxSummary {
		return len(all), all[:maxSummary]
	}
	return len(all), all
}

// Save grava o trabalho no repositório: commit com a identidade de quem edita e envio só em avanço rápido. Se o
// repositório avançou por outro caminho, não mescla: o trabalho fica no commit local e a IA é quem oferece a mesclagem.
func (s *Service) Save(ctx context.Context, u *users.User, appID string) (*SaveResult, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()

	pre := s.changedFiles(ctx, app) // o que será salvo, antes de o commit zerar a diferença
	res, files, err := s.save(ctx, u, app)
	details := map[string]any{"files": files, "result": res.Result}
	if res.Commits > 0 {
		details["commits"], details["summary"] = res.Commits, res.Summary
	}
	s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspaceSave, app.ID, details)
	s.recordAgentActivity(ctx, u.OrgID, u.ID, app, pre)
	if res.Result == SavePushed || res.Result == SaveConflict || res.Result == SaveUnreachable {
		_ = s.writeEnvFile(ctx, app.ID, lastSaveFile, res.Result+"\nat="+s.now().UTC().Format(time.RFC3339)+"\n")
	}
	return res, err
}

func (s *Service) save(ctx context.Context, u *users.User, app *apps.App) (*SaveResult, int, error) {
	if _, err := s.git(ctx, app, "add", "-A"); err != nil {
		return &SaveResult{Result: "error"}, 0, err
	}
	staged, err := s.git(ctx, app, "diff", "--cached", "--name-status", "--no-renames", "-z")
	if err != nil {
		return &SaveResult{Result: "error"}, 0, err
	}
	changes := parseNameStatus(staged)
	files := len(changes)
	if files > 0 {
		subject, body := commitMessage(s.language(ctx, u.OrgID), changes)
		if _, err := s.git(ctx, app, "commit", "-q", "-m", subject, "-m", body); err != nil {
			return &SaveResult{Result: "error"}, files, err
		}
	}
	branch := branchOf(app)
	ahead := 0
	if n, err := s.git(ctx, app, "rev-list", "--count", "origin/"+branch+"..HEAD"); err == nil {
		ahead, _ = strconv.Atoi(strings.TrimSpace(n))
	} else if files == 0 {
		return &SaveResult{Result: SaveNothing}, 0, nil
	}
	if files == 0 && ahead == 0 {
		return &SaveResult{Result: SaveNothing}, 0, nil
	}
	if _, err := s.git(ctx, app, "fetch", "-q", "origin", branch); err != nil {
		return &SaveResult{Result: SaveUnreachable}, files, ErrRepoUnreachable
	}
	if n, err := s.git(ctx, app, "rev-list", "--count", "HEAD..origin/"+branch); err == nil && strings.TrimSpace(n) != "0" {
		return &SaveResult{Result: SaveConflict}, files, ErrRepoConflict
	}
	sent, subjects := s.pendingCommits(ctx, app, branch)
	if _, err := s.git(ctx, app, "push", "-q", "origin", "HEAD:"+branch); err != nil {
		if strings.Contains(err.Error(), "non-fast-forward") || strings.Contains(err.Error(), "rejected") {
			return &SaveResult{Result: SaveConflict}, files, ErrRepoConflict
		}
		return &SaveResult{Result: SaveUnreachable}, files, ErrRepoUnreachable
	}
	sha, _ := s.git(ctx, app, "rev-parse", "--short", "HEAD")
	res := &SaveResult{Result: SavePushed, Commit: strings.TrimSpace(sha), Commits: sent}
	res.Summary = subjects
	return res, files, nil
}

// SyncPublicationError mantém ~/.averitor/last-publication-error.txt igual à última publicação: com falha, grava o fim do
// log já mascarado; com sucesso (ou sem publicação), apaga. Só faz algo com o ambiente ligado.
func (s *Service) SyncPublicationError(ctx context.Context, appID string, failed bool, stage, logTail string) {
	content := ""
	if failed {
		tail := []rune(strings.TrimSpace(logTail))
		if len(tail) > publicationError {
			tail = tail[len(tail)-publicationError:]
		}
		content = "failed_stage=" + stage + "\n" + string(tail) + "\n"
	}
	if err := s.writeEnvFile(ctx, appID, pubErrorFile, content); err != nil {
		return // ambiente desligado: a sincronização acontece de novo ao ligar
	}
}

// syncLatestPublication roda ao ligar o ambiente, para cobrir uma publicação que falhou com o ambiente desligado.
func (s *Service) syncLatestPublication(ctx context.Context, appID string) {
	if s.Publications == nil {
		return
	}
	p, err := s.Publications.Latest(ctx, appID)
	if err != nil {
		return
	}
	if p == nil {
		s.SyncPublicationError(ctx, appID, false, "", "")
		return
	}
	if p.Final() && p.State == "failed" {
		s.SyncPublicationError(ctx, appID, true, p.FailedStage, p.LogTail)
	} else if p.State == "success" {
		s.SyncPublicationError(ctx, appID, false, "", "")
	}
}

// transportOf devolve o transporte HTTP que alcança o ambiente (pelo agente do host remoto); nil quando é direto, como no
// servidor local.
func (s *Service) transportOf(appID string) http.RoundTripper {
	if s.Transport == nil {
		return nil
	}
	return s.Transport(appID)
}

// probeClient é o cliente das sondas HTTP de um endereço host:porta do ambiente (averitor-ws-{id}:{porta}).
func (s *Service) probeClient(addr string) *http.Client {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if rt := s.transportOf(strings.TrimPrefix(host, "averitor-ws-")); rt != nil {
		return &http.Client{Transport: rt}
	}
	return http.DefaultClient
}

func (s *Service) previewAddr(appID string, port int) string {
	addr := docker.Addr(appID)
	if s.Addr != nil {
		addr = s.Addr(appID)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func (s *Service) portOpen(ctx context.Context, addr string) bool {
	if s.Probe != nil {
		return s.Probe(ctx, addr)
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Preview diz se o app da prévia está de pé e, com start, o inicia uma única vez (a porta aberta pela IA ou por um clique
// anterior conta como em execução). O comando é o start_command da Receita, executado só dentro do ambiente.
func (s *Service) Preview(ctx context.Context, u *users.User, appID string, start bool) (*PreviewResult, error) {
	return s.preview(ctx, u, appID, start, false)
}

// RestartPreview reinicia o app da prévia: encerra o que está rodando e o inicia de novo, relendo o .env. Sem comando de
// início na Receita não há como reiniciar (devolve PreviewUnconfigured).
func (s *Service) RestartPreview(ctx context.Context, u *users.User, appID string) (*PreviewResult, error) {
	return s.preview(ctx, u, appID, true, true)
}

// preview é o corpo de Preview; com restart, ignora que o app já está de pé e a tentativa recente e o inicia de novo.
func (s *Service) preview(ctx context.Context, u *users.User, appID string, start, restart bool) (*PreviewResult, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return nil, err
	}
	cmd := strings.TrimSpace(ver.StartCommand)
	url := "/w/" + app.Name + "/preview/"
	found := s.rememberPreview(app.ID, s.findPreview(ctx, app, ver))
	running := found.Port // porta do app que já está de pé, para liberá-la ao reiniciar
	if restart && cmd != "" && ver.PreviewPort != 0 {
		found.Port, found.LocalOnly = 0, 0
		s.previewMu.Lock()
		delete(s.previewSince, app.ID)
		s.previewMu.Unlock()
	}
	// um app que subiu antes de as dependências serem instaladas não as enxerga (o Python só lê ~/.local se a pasta já
	// existia ao iniciar): num clique da pessoa, reinicia o app em vez de só abri-lo
	if found.Port != 0 && start && cmd != "" && ver.PreviewPort != 0 && s.depsStale(ctx, app.ID, craftHome+"/"+app.Name) {
		found.Port = 0
	}
	if found.Port != 0 {
		if start {
			s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspacePreview, app.ID, map[string]any{"result": "already_running"})
		}
		return &PreviewResult{State: PreviewRunning, URL: url}, nil
	}
	if found.LocalOnly != 0 {
		// o app só aceita conexões locais: o Averitor põe de pé um encaminhador dentro do ambiente, uma vez por clique
		s.previewMu.Lock()
		since, tried := s.previewSince[app.ID]
		s.previewMu.Unlock()
		if tried && s.now().Sub(since) < previewTimeout {
			return &PreviewResult{State: PreviewStarting}, nil
		}
		if start && s.startForward(ctx, app, found.LocalOnly) == nil {
			s.markPreview(app.ID)
			s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspacePreview, app.ID, map[string]any{"result": "forwarded"})
			return &PreviewResult{State: PreviewStarting}, nil
		}
		return &PreviewResult{State: PreviewLocalOnly}, nil
	}
	if cmd == "" || ver.PreviewPort == 0 {
		if start {
			s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspacePreview, app.ID, map[string]any{"result": "unconfigured"})
		}
		return &PreviewResult{State: PreviewUnconfigured}, nil
	}
	s.previewMu.Lock()
	since, tried := s.previewSince[app.ID]
	s.previewMu.Unlock()
	if !start {
		switch {
		case tried && s.now().Sub(since) < previewTimeout:
			return s.previewWaiting(ctx, app.ID), nil
		case tried:
			return s.previewFailed(ctx, app.ID), nil
		}
		return &PreviewResult{State: PreviewStopped}, nil
	}
	if tried && s.now().Sub(since) < previewTimeout {
		return s.previewWaiting(ctx, app.ID), nil
	}
	if tried && s.depsState(ctx, app.ID) == "installing" { // não reinicia o app enquanto o pip ainda trabalha
		return &PreviewResult{State: PreviewStarting, Step: "deps"}, nil
	}
	port := found.Want
	if running != 0 {
		port = running
	}
	if port == 0 {
		port = ver.PreviewPort
	}
	rendered := recipes.RenderStartCommand(cmd, port, "/w/"+app.Name+"/preview")
	// antes de iniciar, encerra o que ainda segura a porta (um teste da IA, uma instância anterior): senão o app não sobe
	const script = `cd "$1" || exit 1; mkdir -p "$HOME/.averitor"; ` +
		`if [ "$6" = 1 ] && [ -f "$HOME/.averitor/preview.pid" ]; then kill -- "-$(cat "$HOME/.averitor/preview.pid")" 2>/dev/null; fi; ` +
		`[ -n "$4" ] && python3 -c "$3" "$4" >"$HOME/.averitor/free-port.log" 2>&1; ` +
		`setsid sh -c "$5
set -a; if [ -f ./.env ] && ( . ./.env ) >/dev/null 2>&1; then . ./.env; fi; set +a; $2" >"$HOME/.averitor/preview.log" 2>&1 </dev/null & echo $! > "$HOME/.averitor/preview.pid"`
	free := ""
	if appPort(port) {
		free = strconv.Itoa(port)
	}
	again := "0"
	if restart {
		again = "1"
	}
	args := []string{"sh", "-c", script, "sh", craftHome + "/" + app.Name, rendered, freePortScript, free, depsScript, again}
	if _, err := s.Runtime.ExecOutput(ctx, app.ID, "", args, nil); err != nil {
		s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspacePreview, app.ID, map[string]any{"result": "failed"})
		return &PreviewResult{State: PreviewFailed}, nil
	}
	s.markPreview(app.ID)
	s.record(ctx, u.OrgID, u.ID, audit.ActionWorkspacePreview, app.ID, map[string]any{"result": map[bool]string{false: "started", true: "restarted"}[restart]})
	return &PreviewResult{State: PreviewStarting}, nil
}

func (s *Service) markPreview(appID string) {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if s.previewSince == nil {
		s.previewSince = map[string]time.Time{}
	}
	s.previewSince[appID] = s.now()
}

// PublicationState é o estado simples da última publicação mostrado na barra do editor.
type PublicationState struct {
	State string `json:"state"` // queued, building, live ou failed
	At    string `json:"at"`
	// ID identifica a publicação: a barra do editor o usa para não confundir a publicação anterior com a do envio.
	ID string `json:"id,omitempty"`
}

// PublicationState devolve o estado da última publicação do app; 404 se o app nunca foi publicado.
func (s *Service) PublicationState(ctx context.Context, u *users.User, appID string) (*PublicationState, error) {
	app, _, err := s.editing(ctx, u, appID)
	if err != nil {
		return nil, err
	}
	if s.Publications != nil {
		p, err := s.Publications.Latest(ctx, app.ID)
		if err != nil {
			return nil, err
		}
		if p != nil {
			at := p.FinishedAt
			if at == "" {
				at = p.StartedAt
			}
			switch p.State {
			case "queued":
				return &PublicationState{State: "queued", At: at, ID: p.ID}, nil
			case "success":
				return &PublicationState{State: "live", At: at, ID: p.ID}, nil
			case "failed":
				return &PublicationState{State: "failed", At: at, ID: p.ID}, nil
			}
			return &PublicationState{State: "building", At: at, ID: p.ID}, nil
		}
	}
	switch app.LastPublicationStatus {
	case "success":
		return &PublicationState{State: "live"}, nil
	case "failed":
		return &PublicationState{State: "failed"}, nil
	case "running", "queued":
		return &PublicationState{State: "building"}, nil
	}
	return nil, apierr.NotFound()
}
