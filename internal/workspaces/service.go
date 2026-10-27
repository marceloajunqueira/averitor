package workspaces

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/prompts"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
)

// npmCacheDir é onde o cache do npm da área fica montado dentro do ambiente.
const npmCacheDir = "/var/cache/averitor/npm"

// Erros de abertura (todos viram códigos estáveis da API).
var (
	ErrCapacityFull = &codedError{http.StatusServiceUnavailable, apierr.CodeCapacityFull, "limite de ambientes ligados atingido"}
	ErrDiskLimit    = &codedError{http.StatusConflict, "workspace.disk_limit", "o ambiente passou do limite de disco"}
	ErrNotReady     = &codedError{http.StatusConflict, "workspace.not_ready", "o ambiente ainda está sendo preparado"}
	ErrNotStopped   = &codedError{http.StatusConflict, "workspace.not_stopped", "o ambiente não está desligado"}
	ErrNoAccess     = &codedError{http.StatusForbidden, apierr.CodeForbidden, "sem acesso a este ambiente"}
	ErrNoTerminal   = &codedError{http.StatusForbidden, "workspace.terminal_disabled", "o terminal não está liberado para este app"}
	ErrStartFailed  = &startFailure{err: errors.New("não foi possível ligar o ambiente")}
)

// startFailure é a falha ao ligar o ambiente; detail (se houver) mostra o motivo, por exemplo o fim do log do ambiente.
type startFailure struct {
	err    error
	detail string
}

func (e *startFailure) Error() string { return e.err.Error() }
func (e *startFailure) Unwrap() error { return e.err }
func (e *startFailure) APIError() *apierr.Error {
	return apierr.New(http.StatusInternalServerError, "workspace.start_failed", map[string]any{"detail": e.detail})
}

// startDetail resume por que o ambiente não ligou, sem segredos, para mostrar a quem abriu.
func startDetail(err error) string {
	var se *docker.StartError
	if !errors.As(err, &se) {
		return ""
	}
	d := providers.Redact(fmt.Sprintf("O ambiente encerrou logo ao iniciar (código %d). %s", se.ExitCode, se.Log))
	if r := []rune(d); len(r) > 600 {
		d = string(r[:600]) + "…"
	}
	return d
}

type codedError struct {
	status int
	code   string
	msg    string
}

func (e *codedError) Error() string { return e.msg }
func (e *codedError) APIError() *apierr.Error {
	return apierr.New(e.status, e.code, nil)
}

// Runtime é a parte do cliente Docker que o serviço usa (docker.Client a implementa).
type Runtime interface {
	Start(ctx context.Context, spec docker.StartSpec) (*docker.Started, error)
	Stop(ctx context.Context, appID string) error
	ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error)
	// PrepareWorkdir deixa a pasta do app (/home/averitor/{name}) com o dono do ambiente antes de ligá-lo.
	PrepareWorkdir(ctx context.Context, appID, name string) error
	Attach(ctx context.Context, appID string) error
	Reconcile(ctx context.Context) ([]docker.Running, error)
}

// Placer escolhe e guarda o host do ambiente (wshosts.ServiceAdapter). Place reserva a capacidade e devolve um erro com
// NoCapacity() verdadeiro quando nenhum host serve.
type Placer interface {
	Place(ctx context.Context, tenantID, appID string, memBytes, diskBytes, cpuMillis int64, image string) error
	Confirm(ctx context.Context, appID string) error
	Stopped(ctx context.Context, appID string) error
	// Forget apaga a colocação (o ambiente de um host perdido é recriado em outro host).
	Forget(ctx context.Context, appID string) error
}

// DiskGuard mede o disco e recusa novo start acima do limite (scheduler.DiskDeps).
type DiskGuard interface {
	Over(ctx context.Context, app *apps.App, ws *apps.Workspace) error
	MeasureApp(ctx context.Context, app *apps.App, ws *apps.Workspace) error
}

var _ DiskGuard = (*scheduler.DiskDeps)(nil)

// ConnectionReader lê as integrações (implementado por connections.Service).
type ConnectionReader interface {
	Get(ctx context.Context, orgID, id string) (*connections.Connection, error)
}

// GitCredentials entrega o token OAuth da pessoa para o git do ambiente (o envio sai em nome dela).
type GitCredentials interface {
	Enabled(ctx context.Context, orgID string) bool
	Access(ctx context.Context, orgID, userID string) (token string, ok bool, err error)
}

// BrandReader entrega a identidade visual da empresa (implementado por branding.Service).
type BrandReader interface {
	PromptBrand(ctx context.Context, orgID string) (*prompts.Brand, error)
}

// AIProxy é o proxy de IA (internal/aiproxy), opcional: quando presente, o ambiente recebe uma credencial dele no lugar da chave
// real e a credencial é revogada ao desligar o ambiente.
type AIProxy interface {
	// Issue cria a credencial do ambiente (revogando as anteriores dele).
	Issue(ctx context.Context, tenantID, appID, workspaceID, keyID string) (string, error)
	RevokeWorkspace(ctx context.Context, tenantID, workspaceID string) error
	// URL é o endereço do proxy visto de dentro do ambiente (http://averitor-ai:8090/v1).
	URL() string
}

// Service abre, inicia e para os ambientes, respeitando acesso, capacidade, disco e bloqueio.
type Service struct {
	Apps     *apps.Repo
	Areas    *areas.Repo
	Recipes  *recipes.Repo
	Settings *settings.Service
	AIKeys   *aikeys.Service
	// AIProxy (opcional) é o proxy de IA; sem ele o ambiente recebe a chave real, como sempre foi.
	AIProxy AIProxy
	// Brand (opcional) entrega a marca da empresa para as Receitas que pedem a identidade visual.
	Brand BrandReader
	// DefaultImage é a imagem do ambiente das Receitas que não definem a própria; ImageFor (opcional) escolhe a do agente.
	DefaultImage string
	ImageFor     func(suffix string) string
	Keys         *provisioning.Keys
	Lock         *Lock
	Windows      *Windows
	Runtime      Runtime
	Alerts       *alerts.Service
	Disk         DiskGuard
	Audit        *audit.Recorder
	DB           *db.DB
	Now          Clock
	// Queue é a fila dos processos pesados: ligar e desligar ambientes entram nela e só alguns rodam ao mesmo
	// tempo. Sem fila, tudo roda na hora, dentro da requisição.
	Queue *jobs.Queue
	// Git, quando definido e ligado, faz o git do ambiente usar HTTPS com o token de quem detém o editor, em vez da
	// chave de implantação do app.
	Git GitCredentials
	// Conns (opcional) lê a integração de origem do código: o endereço HTTPS do git do ambiente segue o dela.
	Conns ConnectionReader
	// Publications (opcional) deixa o ambiente saber a última publicação: o erro vai para a IA em last-publication-error.txt.
	Publications *publications.Repo
	// Addr e Probe (opcionais; padrão docker.Addr e conexão TCP) servem à prévia: onde está o ambiente e se a porta do app abriu.
	Addr  func(appID string) string
	Probe func(ctx context.Context, addr string) bool
	// Transport (opcional) devolve o transporte HTTP que alcança o ambiente de um host remoto (pelo agente); nil para o servidor local.
	Transport func(appID string) http.RoundTripper
	// Placer (opcional) escolhe o host de cada ambiente na primeira ligação e reserva capacidade (spec 005). Sem ele, tudo roda
	// no servidor local, como antes.
	Placer Placer
	// Speaks (opcional) substitui a sonda HTTP que confirma que a porta aberta é o app e não outro serviço.
	Speaks func(ctx context.Context, addr string) bool
	// GateReady faz o ambiente só contar como ligado depois que a interface do agente atende (sonda HTTP).
	GateReady bool
	// HostMemory (opcional) devolve a memória total e a disponível do servidor; com menos de minHostFreeBytes livres, nenhum ambiente liga.
	HostMemory func() (total, available uint64, err error)

	readyMu      sync.Mutex
	readyApps    map[string]bool // app -> a interface do agente já atendeu desde que o ambiente ligou
	previewMu    sync.Mutex
	previewSince map[string]time.Time // app -> quando a prévia foi iniciada
	portMu       sync.Mutex
	portCache    map[string]portEntry // app -> porta achada para a prévia (PreviewPortFor)

	mu    sync.Mutex
	perID map[string]*sync.Mutex

	gitMu    sync.Mutex
	gitSeen  map[string]string // app -> pessoa e hash do último token gravado no ambiente
	checking map[string]bool   // app -> o checkout inicial está sendo repetido (ensureCheckout)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// appLock serializa abrir/parar do mesmo app.
func (s *Service) appLock(appID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.perID == nil {
		s.perID = map[string]*sync.Mutex{}
	}
	m, ok := s.perID[appID]
	if !ok {
		m = &sync.Mutex{}
		s.perID[appID] = m
	}
	return m
}

func (s *Service) record(ctx context.Context, orgID, actor, action, appID string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actor, Action: action, TargetType: "app", TargetID: appID, Details: details})
	}
}

// CanAccess diz se a pessoa pode abrir o ambiente: admin ou membro da área do app.
func (s *Service) CanAccess(ctx context.Context, u *users.User, app *apps.App) (bool, error) {
	if u.Role == users.RoleAdmin {
		return true, nil
	}
	return s.Areas.IsMember(ctx, app.AreaID, u.ID)
}

// OpenResult é o que a SPA precisa para abrir o editor.
type OpenResult struct {
	URL      string `json:"url"`
	WindowID string `json:"windowId"`
	Started  bool   `json:"started"`
	// Agent é o agente de código da Receita; UI diz se o ambiente abre a IDE ("ide") ou só a conversa ("chat");
	// Preview indica que a Receita define como iniciar o app (comando e porta) para o botão "Pré-visualizar".
	Agent   string `json:"agent"`
	UI      string `json:"ui"`
	Preview bool   `json:"preview"`
}

// agentInfo lê, da versão da Receita do app, o agente, o tipo de interface e se há prévia; sem a versão, vale o padrão (Zoo Code, IDE).
func (s *Service) agentInfo(ctx context.Context, app *apps.App) (agent, ui string, preview bool) {
	agent, ui = recipes.AgentZoo, recipes.KindIDE
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return
	}
	if cfg, err := recipes.ParseEditorConfig(ver.EditorConfig); err == nil {
		agent = cfg.Agent
		if spec, ok := recipes.Agent(cfg.Agent); ok {
			ui = spec.Kind
		}
	}
	return agent, ui, strings.TrimSpace(ver.StartCommand) != "" && ver.PreviewPort != 0
}

// Open abre o editor para a pessoa: liga o ambiente se estiver em pausa e adquire o bloqueio.
func (s *Service) Open(ctx context.Context, u *users.User, appID string) (*OpenResult, error) {
	app, err := s.Apps.Get(ctx, u.OrgID, appID)
	if err != nil {
		return nil, err
	}
	ok, err := s.CanAccess(ctx, u, app)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoAccess
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()

	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	if ws.State == apps.StatePreparing {
		return nil, ErrNotReady
	}
	if ws.State == apps.StateRunning && !s.containerAlive(ctx, ws.AppID) {
		// o contêiner morreu (por exemplo, SIGKILL por falta de memória) com o banco ainda dizendo "ligado": sem
		// isto toda abertura falha ao gravar a identidade e o ambiente nunca religa
		if err := s.markStopped(ctx, ws); err != nil {
			return nil, err
		}
		ws.State = apps.StateStopped
	}
	st, err := s.Settings.Get(ctx, u.OrgID)
	if err != nil {
		return nil, err
	}
	starting := ws.State != apps.StateRunning
	if starting {
		if err := s.checkAgent(ctx, u.OrgID, app); err != nil {
			return nil, err
		}
		if err := s.Disk.Over(ctx, app, ws); err != nil {
			if errors.Is(err, scheduler.ErrDiskLimit) {
				return nil, ErrDiskLimit
			}
			return nil, err
		}
		if err := s.checkCapacity(ctx, u.OrgID, app, ws, st); err != nil {
			return nil, err
		}
	}

	if err := s.Lock.Acquire(ctx, ws.ID, u.ID); err != nil {
		return nil, err
	}

	identity := func(ctx context.Context) error {
		if err := s.writeIdentity(ctx, app.ID, u); err != nil {
			return fmt.Errorf("gravar identidade do commit: %w", err)
		}
		s.SyncGit(ctx, u.OrgID, app, u)
		s.ensureCheckout(app)
		s.syncLatestPublication(ctx, app.ID)
		return nil
	}
	if starting {
		release := func(ctx context.Context) { _ = s.Lock.ReleaseIfHeldBy(ctx, ws.ID, u.ID) }
		if err := s.launch(ctx, u.OrgID, app, ws, u.Language, identity, release); err != nil {
			return nil, err
		}
	} else if err := identity(ctx); err != nil {
		return nil, err
	}
	wid, err := s.Windows.Open(ctx, ws.ID, u.ID, KindEditor)
	if err != nil {
		return nil, err
	}
	agent, ui, preview := s.agentInfo(ctx, app)
	return &OpenResult{URL: "/w/" + app.Name + "/", WindowID: wid, Started: starting, Agent: agent, UI: ui, Preview: preview}, nil
}

// launch liga o ambiente. Sem fila, liga na hora e roda after (por exemplo, gravar a identidade do commit); com fila,
// só enfileira e devolve: o trabalho roda quando houver vaga. Se a ligação falhar, failed desfaz o que a abertura
// já tinha feito. pref é o idioma preferido de quem pediu (vazio = o padrão da instalação).
func (s *Service) launch(ctx context.Context, orgID string, app *apps.App, ws *apps.Workspace, pref string,
	after func(ctx context.Context) error, failed func(ctx context.Context)) error {
	if s.Queue == nil {
		if err := s.start(ctx, orgID, app, ws, pref); err != nil {
			if failed != nil {
				failed(ctx)
			}
			return err
		}
		if after != nil {
			if err := after(ctx); err != nil {
				s.abortStart(ctx, app, ws)
				return asStartFailure(err)
			}
		}
		return nil
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStarting, "", ""); err != nil {
		return err
	}
	s.Queue.SubmitFor(orgID, jobs.ClassStart, app.ID, func(ctx context.Context) error {
		err := s.runQueuedStart(ctx, orgID, app, pref, after)
		if err != nil {
			slog.Warn("não foi possível ligar o ambiente", "app", app.Name, "err", err)
			if failed != nil {
				failed(context.WithoutCancel(ctx))
			}
		}
		return err
	})
	return nil
}

func (s *Service) runQueuedStart(ctx context.Context, orgID string, app *apps.App, pref string, after func(ctx context.Context) error) error {
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	switch ws.State {
	case apps.StateStarting:
		st, err := s.Settings.Get(ctx, orgID)
		if err != nil {
			return err
		}
		if err := s.checkCapacity(ctx, orgID, app, ws, st); err != nil { // a vaga pode ter acabado enquanto esperava na fila
			_ = s.Apps.SetWorkspaceRuntime(context.WithoutCancel(ctx), ws.ID, apps.StateStopped, "", "")
			return err
		}
		if err := s.start(ctx, orgID, app, ws, pref); err != nil {
			return err
		}
	case apps.StateRunning:
	default:
		return nil // desligado enquanto esperava na fila
	}
	if after != nil {
		if err := after(ctx); err != nil {
			s.abortStart(ctx, app, ws)
			return asStartFailure(err)
		}
	}
	return nil
}

// abortStart desfaz uma ligação que deu errado depois de o ambiente subir (por exemplo, ele encerrou em seguida): sem
// isto o ambiente ficaria marcado como ligado e a pessoa só veria um erro ao tentar acessá-lo.
func (s *Service) abortStart(ctx context.Context, app *apps.App, ws *apps.Workspace) {
	bg := context.WithoutCancel(ctx)
	_ = s.Runtime.Stop(bg, app.ID)
	s.placementStopped(bg, app.ID)
	_ = s.Apps.SetWorkspaceRuntime(bg, ws.ID, apps.StateError, "", "")
}

// asStartFailure mostra o motivo (por exemplo, o ambiente ter encerrado) a quem abriu, em vez de um erro interno.
func asStartFailure(err error) error {
	if err == nil {
		return nil
	}
	var sf *startFailure
	if errors.As(err, &sf) {
		return err
	}
	return &startFailure{err: err, detail: startDetail(err)}
}

// StartStatus é o andamento da ligação de um ambiente: state "queued" (Position é a vez na fila), "starting"
// ou "running".
type StartStatus struct {
	State    string `json:"state"`
	Position int    `json:"position,omitempty"`
	// Step é a etapa da ligação (container, repo ou agent) e Deps, as dependências Python (installing ou failed), com state "starting".
	Step string `json:"step,omitempty"`
	Deps string `json:"deps,omitempty"`
}

// Status informa como vai a ligação do ambiente; se ela falhou, devolve o erro dela.
func (s *Service) Status(ctx context.Context, u *users.User, appID string) (*StartStatus, error) {
	app, err := s.Apps.Get(ctx, u.OrgID, appID)
	if err != nil {
		return nil, err
	}
	ok, err := s.CanAccess(ctx, u, app)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoAccess
	}
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	var info jobs.Info
	var known bool
	if s.Queue != nil {
		info, known = s.Queue.Info(jobs.ClassStart, app.ID)
	}
	switch ws.State {
	case apps.StateRunning:
		if s.AgentReady(ctx, app) {
			return &StartStatus{State: "running"}, nil
		}
		st := &StartStatus{State: "starting", Step: "container"}
		if step, deps := s.bootInfo(ctx, app.ID); step != "" {
			st.Step, st.Deps = step, deps
		}
		return st, nil
	case apps.StatePreparing:
		return nil, ErrNotReady
	case apps.StateStarting:
		if known && info.State == jobs.StateQueued {
			return &StartStatus{State: "queued", Position: info.Position}, nil
		}
		return &StartStatus{State: "starting", Step: "container"}, nil
	}
	if known && info.State == jobs.StateFailed && info.Err != nil {
		return nil, info.Err
	}
	return nil, ErrStartFailed
}

// RequestStop desliga o ambiente pela fila de desligamentos e espera o resultado.
func (s *Service) RequestStop(ctx context.Context, orgID, actorID, appID, reason string) error {
	if s.Queue == nil {
		return s.Stop(ctx, orgID, actorID, appID, reason)
	}
	return s.Queue.Do(ctx, jobs.ClassStop, appID, func(ctx context.Context) error {
		return s.Stop(ctx, orgID, actorID, appID, reason)
	})
}

// enqueueStop pede o desligamento sem esperar (varredura do TTL); pedir de novo enquanto o primeiro espera não repete.
func (s *Service) enqueueStop(ctx context.Context, orgID, appID, reason string) error {
	if s.Queue == nil {
		return s.Stop(ctx, orgID, "", appID, reason)
	}
	s.Queue.SubmitFor(orgID, jobs.ClassStop, appID, func(ctx context.Context) error {
		err := s.Stop(ctx, orgID, "", appID, reason)
		if err != nil {
			slog.Warn("não foi possível desligar o ambiente", "app", appID, "reason", reason, "err", err)
		}
		return err
	})
	return nil
}

// minHostFreeBytes é a memória que o servidor precisa ter livre (MemAvailable) para ligar mais um ambiente.
const minHostFreeBytes = 2 << 30

// checkCapacity não conta o próprio ambiente: ao esperar na fila ele já está "starting" e se bloquearia sozinho.
func (s *Service) checkCapacity(ctx context.Context, orgID string, app *apps.App, ws *apps.Workspace, st *settings.Settings) error {
	if s.HostMemory != nil && s.Placer == nil { // com hosts, a memória de cada um é conferida na colocação
		if _, avail, err := s.HostMemory(); err == nil && avail < minHostFreeBytes {
			slog.Warn("pouca memória livre no servidor: ambiente não ligado", "app", app.Name, "availableMB", avail>>20)
			return ErrCapacityFull
		}
	}
	if st.MaxRunning <= 0 {
		return nil
	}
	n, err := s.Apps.CountRunningExcept(ctx, orgID, ws.ID)
	if err != nil {
		return err
	}
	if n < st.MaxRunning {
		return nil
	}
	if s.Alerts != nil {
		_ = s.Alerts.Create(ctx, alerts.Alert{
			OrgID: orgID, Kind: alerts.KindCapacityFull, AppID: app.ID, Severity: alerts.SeverityMedium,
			MessageKey: "alert.capacity_full", Params: map[string]any{"app": app.Name, "running": n, "max": st.MaxRunning},
		})
	}
	return ErrCapacityFull
}

func repoURL(app *apps.App) string {
	var ref struct {
		SSHURL string `json:"sshUrl"`
	}
	_ = json.Unmarshal([]byte(app.RepoRef), &ref)
	return ref.SSHURL
}

// branchOf é a branch padrão do repositório do app (um repositório que já existia pode usar master ou outra).
func branchOf(app *apps.App) string {
	var ref struct {
		Branch string `json:"branch"`
	}
	_ = json.Unmarshal([]byte(app.RepoRef), &ref)
	if b := strings.TrimSpace(ref.Branch); b != "" {
		return b
	}
	return "main"
}

// gitHTTPSURL é o endereço HTTPS do repositório quando o git do ambiente deve usar o token da pessoa; vazio = usa SSH.
func (s *Service) gitHTTPSURL(ctx context.Context, orgID string, app *apps.App) string {
	if s.Git == nil || !s.Git.Enabled(ctx, orgID) {
		return ""
	}
	var ref struct {
		WebURL string `json:"webUrl"`
		Owner  string `json:"owner"`
		Repo   string `json:"repo"`
	}
	_ = json.Unmarshal([]byte(app.RepoRef), &ref)
	// o endereço atual da integração de origem vale mais que o webUrl gravado ao criar o app, que pode estar desatualizado
	if base := s.repoBaseURL(ctx, orgID, app); base != "" && ref.Owner != "" && ref.Repo != "" {
		return base + "/" + url.PathEscape(ref.Owner) + "/" + url.PathEscape(ref.Repo) + ".git"
	}
	web := strings.TrimRight(ref.WebURL, "/")
	if web == "" {
		return ""
	}
	return web + ".git"
}

// repoBaseURL é o endereço da integração Gitea de origem do código da Receita do app; vazio se não há.
func (s *Service) repoBaseURL(ctx context.Context, orgID string, app *apps.App) string {
	if s.Conns == nil {
		return ""
	}
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return ""
	}
	c, err := s.Conns.Get(ctx, orgID, ver.RepoConnectionID)
	if err != nil || c.Provider != "gitea" {
		return ""
	}
	var cfg struct {
		BaseURL string `json:"baseUrl"`
	}
	_ = json.Unmarshal(c.Config, &cfg)
	return strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
}

func (s *Service) forgetGit(appID string) {
	s.gitMu.Lock()
	defer s.gitMu.Unlock()
	delete(s.gitSeen, appID)
}

// SyncGit grava no ambiente o token de quem detém o editor (ou apaga o do detentor anterior). Só toca o ambiente quando
// a pessoa ou o token mudou. Falhas não impedem o uso do editor: o envio de alterações é que não funciona.
func (s *Service) SyncGit(ctx context.Context, orgID string, app *apps.App, u *users.User) {
	if s.gitHTTPSURL(ctx, orgID, app) == "" {
		return
	}
	token, ok, err := s.Git.Access(ctx, orgID, u.ID)
	if err != nil {
		slog.Warn("não foi possível obter o token do git da pessoa", "app", app.Name, "err", err)
		return
	}
	sum := sha256.Sum256([]byte(token))
	state := u.ID + ":" + hex.EncodeToString(sum[:])
	if !ok {
		state = u.ID + ":none"
	}
	s.gitMu.Lock()
	same := s.gitSeen[app.ID] == state
	s.gitMu.Unlock()
	if same {
		return
	}
	script := `rm -f "$HOME/.averitor/git-token"`
	var stdin []byte
	if ok {
		script = `mkdir -p "$HOME/.averitor" && umask 077 && cat > "$HOME/.averitor/git-token.tmp" && mv -f "$HOME/.averitor/git-token.tmp" "$HOME/.averitor/git-token"`
		stdin = []byte(token)
	}
	if _, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script}, stdin); err != nil {
		slog.Warn("não foi possível gravar o token do git no ambiente", "app", app.Name, "err", err)
		return
	}
	s.gitMu.Lock()
	if s.gitSeen == nil {
		s.gitSeen = map[string]string{}
	}
	s.gitSeen[app.ID] = state
	s.gitMu.Unlock()
}

func (s *Service) start(ctx context.Context, orgID string, app *apps.App, ws *apps.Workspace, pref string) error {
	fail := func(err error) error {
		s.placementStopped(ctx, app.ID)
		_ = s.Apps.SetWorkspaceRuntime(context.WithoutCancel(ctx), ws.ID, apps.StateError, "", "")
		return err
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStarting, "", ""); err != nil {
		return err
	}
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return fail(err)
	}
	st, err := s.Settings.Get(ctx, orgID)
	if err != nil {
		return fail(err)
	}
	res, err := recipes.ParseResourcesWith(ver.Resources, recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB})
	if err != nil {
		return fail(err)
	}
	res = res.WithOverride(app.MemoryMB, app.DiskMB)
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return fail(err)
	}
	lang := s.languageFor(ctx, orgID, pref)
	var zoo []byte
	spec, _ := recipes.Agent(cfg.Agent)
	// com o proxy de IA, o ambiente recebe uma credencial dele (uma só por ligação) e nunca a chave real
	var proxyURL, proxyToken string
	viaProxy := func() error {
		if proxyToken != "" {
			return nil
		}
		tok, err := s.AIProxy.Issue(ctx, orgID, app.ID, ws.ID, app.AIKeyID)
		if err != nil {
			return fmt.Errorf("preparar o acesso à IA: %w", err)
		}
		proxyToken, proxyURL = tok, s.AIProxy.URL()
		return nil
	}
	baseMD, err := ver.AgentsMDFor(recipes.PromptContext(lang, app.Name, s.brandFor(ctx, orgID, ver)))
	if err != nil {
		return fail(err)
	}
	limits := ResourceLimits{MemoryMB: res.MemoryMB, CPUs: res.CPUs, DiskMB: res.DiskMB}
	agentsMD := WithTestRules(baseMD, lang, limits)
	var agentFiles []AgentFile
	if spec.IsChat() {
		ai, key, has, err := s.agentKey(ctx, orgID, app)
		if err != nil {
			return fail(err)
		}
		if reason, ok := CheckAgentKey(spec, &ai, has); !ok {
			return fail(agentIncompatible(reason))
		}
		agentsMD = ComposeAgentsMD(baseMD, lang, limits)
		if s.AIProxy != nil && has {
			if err := viaProxy(); err != nil {
				return fail(err)
			}
			key = proxyToken
		}
		if agentFiles, err = RenderAgent(cfg.Agent, RenderInput{
			AI: ai, APIKey: key, Policy: ver.ApprovalPolicy, ListsJSON: ver.ApprovalLists, Language: lang, AppName: app.Name, ProxyURL: proxyURL,
		}); err != nil {
			return fail(err)
		}
	}
	if cfg.Agent == recipes.AgentZoo && app.AIKeyID != "" && s.AIKeys != nil {
		// resolvida a cada ligação: alterar o cadastro da chave vale para todos os apps que a usam
		ai, key, err := s.AIKeys.Resolve(ctx, orgID, app.AIKeyID)
		switch {
		case errors.Is(err, aikeys.ErrNotFound):
		case err != nil:
			return fail(err)
		default:
			if s.AIProxy != nil {
				if err := viaProxy(); err != nil {
					return fail(err)
				}
				key = proxyToken
			}
			if zoo, err = ZooSettingsVia(ai, key, proxyURL, lang, ver.ApprovalPolicy, ver.ApprovalLists, cfg.Zoo); err != nil {
				return fail(err)
			}
		}
	}
	var keyPEM string
	httpsURL := s.gitHTTPSURL(ctx, orgID, app)
	slog.Info("git do ambiente", "app", app.Name, "https", httpsURL != "")
	if httpsURL == "" { // com HTTPS o envio sai com o token da pessoa e a chave de escrita do app não entra no ambiente
		if pair, err := s.Keys.Get(ctx, app.ID, provisioning.KeyWrite); err == nil {
			keyPEM = pair.PrivatePEM
		} else if !errors.Is(err, sql.ErrNoRows) {
			return fail(err)
		}
	}
	files := PrepareFiles(app, agentsMD, zoo, agentFiles, keyPEM)
	env := []string{"AVERITOR_APP=" + app.Name, "AVERITOR_REPO_URL=" + repoURL(app), "AVERITOR_REPO_BRANCH=" + branchOf(app), "AVERITOR_LOCALE=" + lang, "AVERITOR_AGENT=" + cfg.Agent}
	if httpsURL != "" {
		env = append(env, "AVERITOR_GIT_HTTPS_URL="+httpsURL)
	}
	s.forgetGit(app.ID)
	s.forgetReady(app.ID)
	if ver.EditorConfig != "" {
		env = append(env, "AVERITOR_EDITOR_CONFIG="+ver.EditorConfig)
	}
	image := ver.ImageFor(s.DefaultImage, s.ImageFor)
	if s.Placer != nil {
		// o host é escolhido na primeira ligação e depois é sempre o mesmo; a pasta de dados nasce nele
		if err := s.Placer.Place(ctx, orgID, app.ID, int64(res.MemoryMB)<<20, int64(res.DiskMB)<<20, int64(res.CPUs*1000), image); err != nil {
			slog.Warn("não foi possível colocar o ambiente num host", "app", app.Name, "err", err)
			if soft := asSoftFailure(err); soft != nil { // sem capacidade ou com o host fora do ar, o ambiente só continua desligado
				_ = s.Apps.SetWorkspaceRuntime(context.WithoutCancel(ctx), ws.ID, apps.StateStopped, "", "")
				return soft
			}
			return fail(err)
		}
		if e, ok := s.Runtime.(interface {
			EnsureDataDir(ctx context.Context, appID string) error
		}); ok {
			if err := e.EnsureDataDir(ctx, app.ID); err != nil {
				return fail(fmt.Errorf("criar a pasta de dados do app: %w", err))
			}
		}
	}
	if err := s.Runtime.PrepareWorkdir(ctx, app.ID, app.Name); err != nil {
		return fail(fmt.Errorf("preparar a pasta do app: %w", err))
	}
	// cache de pacotes do npm compartilhado entre os apps da mesma área (nunca entre áreas: o cache não autentica os metadados);
	// o runtime do host prepara a pasta e, se não conseguir, o ambiente segue sem cache
	caches := []docker.CacheRef{{Kind: "npm", Key: app.AreaID, ContainerPath: npmCacheDir, EnvVar: "NPM_CONFIG_CACHE"}}
	started, err := s.Runtime.Start(ctx, docker.StartSpec{
		AppID: app.ID, OrgID: orgID, Image: image, Env: env, Files: files, Caches: caches,
		MemoryB: int64(res.MemoryMB) << 20, NanoCPUs: int64(res.CPUs * 1e9),
	})
	if err != nil {
		slog.Warn("o ambiente não ficou de pé", "app", app.Name, "err", err)
		if spec.IsChat() {
			s.alertStartFailed(context.WithoutCancel(ctx), orgID, app, cfg.Agent)
		}
		return fail(&startFailure{err: fmt.Errorf("ligar o ambiente: %w", err), detail: startDetail(err)})
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateRunning, started.ContainerID, started.Network); err != nil {
		return err
	}
	if s.Placer != nil {
		_ = s.Placer.Confirm(ctx, app.ID)
	}
	if err := s.Apps.SetTTLStart(ctx, ws.ID, ""); err != nil {
		return err
	}
	_ = s.Apps.TouchActivity(ctx, ws.ID)
	s.record(ctx, orgID, "", "workspace.start", app.ID, nil)
	return nil
}

// placementStopped avisa o registro de hosts que o ambiente deixou de ocupar memória (parado ou com o start falho).
func (s *Service) placementStopped(ctx context.Context, appID string) {
	if s.Placer != nil {
		_ = s.Placer.Stopped(context.WithoutCancel(ctx), appID)
	}
}

// asSoftFailure reconhece as falhas de colocação em que o ambiente só continua desligado: a falta de capacidade (devolve o erro de
// capacidade que a pessoa já conhece, sem nomes de servidor), o host do ambiente fora do ar ou perdido, o tenant em manutenção e a
// cota do tenant. Outro erro: nil.
func asSoftFailure(err error) error {
	var nc interface{ NoCapacity() bool }
	if errors.As(err, &nc) && nc.NoCapacity() {
		return ErrCapacityFull
	}
	var down interface{ HostDown() bool }
	if errors.As(err, &down) && down.HostDown() { // inclui o tenant em manutenção (MovingError)
		return err
	}
	var over interface{ LimitExceeded() bool } // cota do tenant: o código e o uso vão à pessoa, sem nomes de servidor
	if errors.As(err, &over) && over.LimitExceeded() {
		return err
	}
	return nil
}

func clean(v string) string {
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(strings.TrimSpace(v))
}

// writeIdentity grava a identidade de quem detém o bloqueio; o wrapper de git a usa nos commits (FR-016).
func (s *Service) writeIdentity(ctx context.Context, appID string, u *users.User) error {
	name := clean(u.Name)
	if name == "" {
		name = clean(u.Email)
	}
	content := "name=" + name + "\nemail=" + clean(u.Email) + "\n"
	_, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"sh", "-c", `mkdir -p "$HOME/.averitor" && cat > "$HOME/.averitor/identity"`}, []byte(content))
	return err
}

// ErrNotLost: só o ambiente de um host declarado perdido pode ser recriado.
var ErrNotLost = &codedError{http.StatusConflict, "host.not_lost", "o ambiente não está num servidor perdido"}

// Recreate recria, vazio, o ambiente que ficou num host perdido (FR-014a): apaga a colocação e deixa o ambiente desligado, e o
// próximo start o coloca em outro host e clona de novo o repositório da empresa. Perde-se só o que não foi enviado ao Git e o
// estado do editor. O backup que estava no host perdido já não existe.
func (s *Service) Recreate(ctx context.Context, orgID, actorID, appID string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	var lost interface{ HostLost() bool }
	if err := s.hostError(ctx, app.ID); err == nil || !errors.As(err, &lost) || !lost.HostLost() || s.Placer == nil {
		return ErrNotLost
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	if err := s.Windows.CloseAll(ctx, ws.ID, "", ReasonStopped); err != nil {
		return err
	}
	s.forgetReady(app.ID)
	if err := s.Placer.Forget(ctx, app.ID); err != nil {
		return err
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopped, "", ""); err != nil {
		return err
	}
	_ = s.Apps.SetTTLStart(ctx, ws.ID, "")
	_ = s.Lock.Release(ctx, ws.ID)
	s.record(ctx, orgID, actorID, "workspace.recreate", app.ID, nil)
	return nil
}

// hostError devolve o erro do host do ambiente (indisponível ou perdido), ou nil quando o host está bem ou não há hosts.
func (s *Service) hostError(ctx context.Context, appID string) error {
	if h, ok := s.Runtime.(interface {
		HostError(ctx context.Context, appID string) error
	}); ok {
		return h.HostError(ctx, appID)
	}
	return nil
}

// Stop desliga o ambiente (contêiner e rede) e preserva o diretório do app.
func (s *Service) Stop(ctx context.Context, orgID, actorID, appID, reason string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if err := s.hostError(ctx, app.ID); err != nil {
		return err // host fora do ar: nada muda; o ambiente não vira erro por causa da queda
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	if ws.State != apps.StateRunning && ws.State != apps.StateStarting && ws.State != apps.StateError {
		return nil
	}
	_ = s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopping, ws.ContainerID, ws.NetworkName)
	s.forgetReady(app.ID)
	if ws.State == apps.StateRunning && s.Disk != nil {
		_ = s.Disk.MeasureApp(ctx, app, ws) // medição ao parar (T050); falha não impede de parar
	}
	if err := s.Windows.CloseAll(ctx, ws.ID, "", ReasonStopped); err != nil {
		return err
	}
	if err := s.Runtime.Stop(ctx, app.ID); err != nil {
		_ = s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateError, ws.ContainerID, ws.NetworkName)
		return err
	}
	s.placementStopped(ctx, app.ID)
	if s.AIProxy != nil {
		if err := s.AIProxy.RevokeWorkspace(ctx, orgID, ws.ID); err != nil {
			slog.Warn("não foi possível revogar a credencial de IA do ambiente", "app", app.Name, "err", err)
		}
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopped, "", ""); err != nil {
		return err
	}
	if err := s.Apps.SetTTLStart(ctx, ws.ID, ""); err != nil {
		return err
	}
	_ = s.Lock.Release(ctx, ws.ID)
	s.record(ctx, orgID, actorID, "workspace.stop", app.ID, map[string]any{"reason": reason})
	return nil
}

// WithStopped desliga o ambiente e roda fn com ele desligado; ninguém consegue ligá-lo enquanto fn roda (por exemplo,
// para trocar o diretório de dados por um backup).
func (s *Service) WithStopped(ctx context.Context, orgID, actorID, appID, reason string, fn func(ctx context.Context) error) error {
	if err := s.RequestStop(ctx, orgID, actorID, appID, reason); err != nil {
		return err
	}
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	if ws.State != apps.StateStopped {
		return ErrNotStopped
	}
	return fn(ctx)
}

// ReleaseLock libera o bloqueio na hora (ação do admin).
func (s *Service) ReleaseLock(ctx context.Context, orgID, actorID, appID string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	prev, err := s.Lock.Current(ctx, ws.ID)
	if err != nil {
		return err
	}
	if prev != nil {
		if err := s.Windows.CloseAll(ctx, ws.ID, prev.UserID, ReasonTakeover); err != nil {
			return err
		}
	}
	if err := s.Lock.Release(ctx, ws.ID); err != nil {
		return err
	}
	s.record(ctx, orgID, actorID, "lock.release", app.ID, nil)
	return nil
}

func (s *Service) orgs(ctx context.Context) ([]string, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Sweep é a tarefa do agendador (a cada 15 s): fecha janelas mortas ou inativas e desliga ambientes cujo TTL venceu.
func (s *Service) Sweep(ctx context.Context) error {
	if err := s.Windows.Sweep(ctx); err != nil {
		return err
	}
	if err := s.SweepRevoked(ctx); err != nil {
		return err
	}
	orgs, err := s.orgs(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, org := range orgs {
		st, err := s.Settings.Get(ctx, org)
		if err != nil {
			return err
		}
		wss, err := s.Apps.Workspaces(ctx, org)
		if err != nil {
			return err
		}
		for _, ws := range wss {
			if ws.State != apps.StateRunning || ws.TTLStartedAt == "" {
				continue
			}
			if s.now().Sub(parseTS(ws.TTLStartedAt)) < time.Duration(st.TTLMinutes)*time.Minute {
				continue
			}
			if n, err := s.Windows.OpenCount(ctx, ws.ID); err != nil || n > 0 {
				continue
			}
			if s.hostError(ctx, ws.AppID) != nil {
				continue // o desligamento por inatividade só é decidido quando a central voltar a enxergar o host
			}
			if err := s.enqueueStop(ctx, org, ws.AppID, "ttl"); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// containerAlive diz se o contêiner do app está em execução; se não conseguir consultar, presume que sim.
func (s *Service) containerAlive(ctx context.Context, appID string) bool {
	running, err := s.Runtime.Reconcile(ctx)
	if err != nil {
		return true
	}
	for _, r := range running {
		if r.AppID == appID {
			return r.Running
		}
	}
	return false
}

// markStopped registra no banco que o contêiner não existe mais: fecha as janelas, libera o bloqueio e marca parado.
func (s *Service) markStopped(ctx context.Context, ws *apps.Workspace) error {
	s.forgetReady(ws.AppID)
	s.placementStopped(ctx, ws.AppID)
	if err := s.Windows.CloseAll(ctx, ws.ID, "", ReasonStopped); err != nil {
		return err
	}
	if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopped, "", ""); err != nil {
		return err
	}
	_ = s.Apps.SetTTLStart(ctx, ws.ID, "")
	_ = s.Lock.Release(ctx, ws.ID)
	return nil
}

// Reconcile alinha o banco com os contêineres existentes (após reiniciar o Averitor ou o servidor).
func (s *Service) Reconcile(ctx context.Context) error {
	running, err := s.Runtime.Reconcile(ctx)
	if err != nil {
		return err
	}
	byApp := map[string]docker.Running{}
	for _, r := range running {
		byApp[r.AppID] = r
	}
	orgs, err := s.orgs(ctx)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		wss, err := s.Apps.Workspaces(ctx, org)
		if err != nil {
			return err
		}
		for _, ws := range wss {
			r, has := byApp[ws.AppID]
			alive := has && r.Running
			switch {
			case alive:
				_ = s.Runtime.Attach(ctx, ws.AppID)
				if ws.State != apps.StateRunning {
					if err := s.Apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateRunning, r.ContainerID, docker.NetworkName(ws.AppID)); err != nil {
						return err
					}
				}
			case ws.State == apps.StateRunning || ws.State == apps.StateStarting || ws.State == apps.StateStopping:
				if err := s.markStopped(ctx, &ws); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// MyApp é uma linha da tela do user.
type MyApp struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	AreaName              string `json:"areaName"`
	State                 string `json:"state"`
	PublicURL             string `json:"publicUrl"`
	LastPublicationStatus string `json:"lastPublicationStatus"`
	LastPublicationAt     string `json:"lastPublicationAt,omitempty"`
	InUseBy               string `json:"inUseBy,omitempty"`
	TerminalEnabled       bool   `json:"terminalEnabled"`
	CanTerminal           bool   `json:"canTerminal"`
	// Estado simples da publicação (live, publishing, failed ou none), visível a qualquer membro, e se a pessoa pode gerir.
	PublicationState     string `json:"publicationState"`
	Visibility           string `json:"visibility"`
	CanManagePublication bool   `json:"canManagePublication"`
	// Activity é o build, a ligação ou a pausa em andamento ou esperando na fila, com a posição.
	Activity *jobs.Activity `json:"activity,omitempty"`
}

// MyApps lista os ambientes que a pessoa pode abrir (todos, para o admin; os das suas áreas, para o user).
func (s *Service) MyApps(ctx context.Context, u *users.User) ([]MyApp, error) {
	var list []apps.App
	var err error
	if u.Role == users.RoleAdmin {
		list, err = s.Apps.List(ctx, u.OrgID)
	} else {
		list, err = s.Apps.ListForUser(ctx, u.OrgID, u.ID)
	}
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if all, err := s.Areas.List(ctx, u.OrgID); err == nil {
		for _, a := range all {
			names[a.ID] = a.Name
		}
	}
	out := make([]MyApp, 0, len(list))
	for _, a := range list {
		ws, err := s.Apps.WorkspaceByApp(ctx, a.ID)
		if err != nil {
			continue
		}
		row := MyApp{
			ID: a.ID, Name: a.Name, AreaName: names[a.AreaID], State: s.DisplayState(ctx, &a, ws), PublicURL: a.PublicURL,
			LastPublicationStatus: a.LastPublicationStatus, LastPublicationAt: a.LastPublicationAt,
			TerminalEnabled: a.TerminalEnabled, CanTerminal: a.TerminalEnabled || u.Role == users.RoleAdmin,
			PublicationState: simplePublicationState(a.LastPublicationStatus), Visibility: a.Visibility,
			CanManagePublication: a.PublicationMgmtEnabled || u.Role == users.RoleAdmin,
		}
		if h, err := s.Lock.Current(ctx, ws.ID); err == nil && h != nil && h.UserID != u.ID {
			row.InUseBy = h.Name
		}
		if s.Queue != nil {
			row.Activity = s.Queue.ActivityOf(a.ID)
		}
		out = append(out, row)
	}
	return out, nil
}

// simplePublicationState converte o último status gravado no app no estado simples mostrado a quem usa o app.
func simplePublicationState(status string) string {
	switch status {
	case "success":
		return "live"
	case "failed":
		return "failed"
	case "running", "queued":
		return "publishing"
	}
	return "none"
}

// Resume liga o ambiente em pausa sem abrir janela nem tomar o bloqueio (retomada manual do admin).
func (s *Service) Resume(ctx context.Context, admin *users.User, appID string) error {
	if admin.Role != users.RoleAdmin {
		return ErrNoAccess
	}
	app, err := s.Apps.Get(ctx, admin.OrgID, appID)
	if err != nil {
		return err
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return err
	}
	switch ws.State {
	case apps.StateRunning:
		return nil
	case apps.StatePreparing:
		return ErrNotReady
	}
	if err := s.Disk.Over(ctx, app, ws); err != nil {
		if errors.Is(err, scheduler.ErrDiskLimit) {
			return ErrDiskLimit
		}
		return err
	}
	st, err := s.Settings.Get(ctx, admin.OrgID)
	if err != nil {
		return err
	}
	if err := s.checkCapacity(ctx, admin.OrgID, app, ws, st); err != nil {
		return err
	}
	// sem janela aberta, a contagem do TTL começa já: um ambiente ligado à mão não fica para sempre
	ttl := func(ctx context.Context) error { return s.Apps.SetTTLStart(ctx, ws.ID, ts(s.now())) }
	return s.launch(ctx, admin.OrgID, app, ws, admin.Language, ttl, nil)
}

// OpenTerminal abre uma janela de terminal: o admin sempre pode; os membros da área só nos apps em que o admin
// liberou o terminal. Liga o ambiente se estiver em pausa. O terminal não usa o bloqueio do editor, mas conta
// como janela para o TTL.
func (s *Service) OpenTerminal(ctx context.Context, u *users.User, appID string) (*OpenResult, error) {
	app, err := s.Apps.Get(ctx, u.OrgID, appID)
	if err != nil {
		return nil, err
	}
	ok, err := s.CanAccess(ctx, u, app)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoAccess
	}
	if u.Role != users.RoleAdmin && !app.TerminalEnabled {
		return nil, ErrNoTerminal
	}
	m := s.appLock(app.ID)
	m.Lock()
	defer m.Unlock()
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	if ws.State == apps.StatePreparing {
		return nil, ErrNotReady
	}
	starting := ws.State != apps.StateRunning
	if starting {
		if err := s.Disk.Over(ctx, app, ws); err != nil {
			if errors.Is(err, scheduler.ErrDiskLimit) {
				return nil, ErrDiskLimit
			}
			return nil, err
		}
		st, err := s.Settings.Get(ctx, u.OrgID)
		if err != nil {
			return nil, err
		}
		if err := s.checkCapacity(ctx, u.OrgID, app, ws, st); err != nil {
			return nil, err
		}
		if err := s.launch(ctx, u.OrgID, app, ws, u.Language, nil, nil); err != nil {
			return nil, err
		}
	}
	wid, err := s.Windows.Open(ctx, ws.ID, u.ID, KindTerminal)
	if err != nil {
		return nil, err
	}
	return &OpenResult{URL: "/t/" + app.Name, WindowID: wid, Started: starting}, nil
}
