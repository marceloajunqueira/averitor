// Package providers define as interfaces dos adaptadores de origem de repositório e de destino de
// publicação e o registro que os cria a partir das conexões (contracts/provider-adapters.md).
package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
)

// Códigos estáveis dos erros de provedor.
const (
	CodeUnreachable        = "provider.unreachable"
	CodeCredentialsInvalid = "provider.credentials_invalid"
	CodeConflict           = "provider.conflict"
	CodeNotFound           = "provider.not_found"
	// CodeServiceAccountQuota: o Google não deixa conta de serviço guardar arquivos fora de um Drive compartilhado.
	CodeServiceAccountQuota = "backup.service_account_quota"
)

// Error é o erro de um adaptador; nunca carrega segredos.
type Error struct {
	Code     string
	Provider string
	Op       string
	Err      error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s %s: %s: %v", e.Provider, e.Op, e.Code, e.Err)
	}
	return fmt.Sprintf("%s %s: %s", e.Provider, e.Op, e.Code)
}

func (e *Error) Unwrap() error { return e.Err }

// APIError traduz o erro para a API.
func (e *Error) APIError() *apierr.Error {
	switch e.Code {
	case CodeCredentialsInvalid:
		return apierr.New(http.StatusFailedDependency, apierr.CodeProviderCreds, map[string]any{"provider": e.Provider})
	case CodeUnreachable:
		return apierr.New(http.StatusFailedDependency, apierr.CodeProviderDown, map[string]any{"provider": e.Provider})
	case CodeServiceAccountQuota:
		return apierr.New(http.StatusFailedDependency, CodeServiceAccountQuota, map[string]any{"provider": e.Provider})
	case CodeNotFound:
		return apierr.New(http.StatusFailedDependency, apierr.CodeStepFailed, map[string]any{"provider": e.Provider, "reason": "not_found"})
	default:
		return apierr.New(http.StatusFailedDependency, apierr.CodeStepFailed, map[string]any{"provider": e.Provider, "reason": "conflict"})
	}
}

// CodeOf devolve o código de um erro de provedor, ou "" se o erro é de outra origem.
func CodeOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// AreaRef identifica uma área do Averitor.
type AreaRef struct{ ID, Name, Slug string }

// RemoteArea é o espelho da área no provedor (organização e equipe).
type RemoteArea struct{ Org, TeamID string }

// Member é uma pessoa da área; o Login é opcional e, se vazio, o adaptador procura pelo e-mail.
type Member struct{ Email, Login string }

// RepoSpec descreve o repositório a garantir.
type RepoSpec struct {
	Area        RemoteArea
	Name        string
	Description string
}

// RemoteRepo referencia um repositório no provedor.
type RemoteRepo struct {
	Owner, Name, SSHURL, WebURL, DefaultBranch string
}

// File é um arquivo inicial do repositório.
type File struct{ Path, Content string }

// DeployKey é uma chave pública a instalar no repositório.
type DeployKey struct {
	Title    string
	Key      string
	ReadOnly bool
}

// Webhook é o gatilho de push.
type Webhook struct {
	URL        string
	Secret     string
	AuthHeader string // valor do cabeçalho Authorization (por exemplo, o token do Coolify)
	Events     []string
}

// RepoCapabilities diz o que o provedor espelha e aceita.
type RepoCapabilities struct {
	MirrorsAreas bool // área vira organização/equipe no provedor
	// WebhookAuthHeader diz se os webhooks aceitam um cabeçalho Authorization (o gatilho de deploy do Coolify precisa).
	WebhookAuthHeader bool
}

// RepoProvider é a origem do repositório (Gitea e GitHub).
type RepoProvider interface {
	Name() string // nome do provedor (gitea, github), usado nas rotas de webhook
	Capabilities() RepoCapabilities
	Test(ctx context.Context) error
	EnsureArea(ctx context.Context, area AreaRef) (RemoteArea, error)
	SyncMembers(ctx context.Context, area RemoteArea, members []Member) error
	EnsureRepo(ctx context.Context, spec RepoSpec) (RemoteRepo, error)
	SeedFiles(ctx context.Context, repo RemoteRepo, files []File) error
	EnsureDeployKey(ctx context.Context, repo RemoteRepo, key DeployKey) error
	EnsureWebhook(ctx context.Context, repo RemoteRepo, hook Webhook) error
	FetchSnapshot(ctx context.Context, repo RemoteRepo, ref, dstDir string) error
	// ReadFile lê um arquivo (até 1 MB) do ramo ou commit ref; devolve CodeNotFound se não existir.
	ReadFile(ctx context.Context, repo RemoteRepo, ref, path string) ([]byte, error)
	DeleteRepo(ctx context.Context, repo RemoteRepo) error
	// TransferRepo move o repositório para a organização/equipe de outra área (mover app entre áreas).
	TransferRepo(ctx context.Context, repo RemoteRepo, to RemoteArea) (RemoteRepo, error)
}

// RemoteProject e RemoteApp referenciam objetos do destino de publicação.
type RemoteProject struct{ UUID string }
type RemoteApp struct{ UUID, Name string }

// PublishSpec descreve a aplicação a publicar.
type PublishSpec struct {
	Project      RemoteProject
	Name         string // {area}-{app}
	Repo         RemoteRepo
	Branch       string
	ReadKeyPEM   string // chave privada somente leitura, entregue ao destino
	ReadKeyTitle string
	// AppID é o id do app no Averitor; marca o app criado no destino para reconhecer sobras de apps já excluídos.
	AppID         string
	ComposeFile   string
	ExposedPort   string
	InstantDeploy bool
}

// HeaderAuth é o cabeçalho de autorização do gancho de deploy.
type HeaderAuth struct{ Name, Value string }

// DeployStatus é o resultado da última publicação.
type DeployStatus struct {
	State      string // none, queued, running, success, failed
	Message    string
	FinishedAt time.Time
}

// Final diz se o estado não muda mais sozinho.
func (d DeployStatus) Final() bool { return d.State == "success" || d.State == "failed" }

// Publisher é o destino de publicação (Coolify).
type Publisher interface {
	Test(ctx context.Context) error
	EnsureProject(ctx context.Context, area AreaRef) (RemoteProject, error)
	EnsureApp(ctx context.Context, spec PublishSpec) (RemoteApp, error)
	SetDomain(ctx context.Context, app RemoteApp, host string) error
	DeployHookURL(ctx context.Context, app RemoteApp) (string, HeaderAuth, error)
	// Deploy pede uma nova publicação (usado quando o provedor do repositório não chama o gancho de deploy).
	Deploy(ctx context.Context, app RemoteApp) error
	LatestDeployment(ctx context.Context, app RemoteApp) (DeployStatus, error)
	DeleteApp(ctx context.Context, app RemoteApp) error

	// Capabilities diz o que o destino faz; o portal esconde o que não é oferecido.
	Capabilities() PublisherCapabilities
	// ListEnv devolve as variáveis atuais do app no destino (valores incluídos), para detectar deriva.
	ListEnv(ctx context.Context, app RemoteApp) ([]EnvVar, error)
	// SyncEnv é idempotente: cria ou atualiza set e remove os nomes de remove.
	SyncEnv(ctx context.Context, app RemoteApp, set []EnvVar, remove []string) error
	// Restart reinicia o app aplicando as variáveis novas.
	Restart(ctx context.Context, app RemoteApp) error
	// ListDeployments devolve as publicações mais recentes primeiro.
	ListDeployments(ctx context.Context, app RemoteApp, limit int) ([]Deployment, error)
	// DeploymentLog devolve o texto da publicação a partir de offset (bytes), o próximo offset e se terminou.
	DeploymentLog(ctx context.Context, app RemoteApp, ref string, offset int) (text string, next int, done bool, err error)
	// AppLog devolve as últimas linhas de saída do app em execução.
	AppLog(ctx context.Context, app RemoteApp, lines int) (string, error)
	// PinCommit fixa o commit publicado; sha vazio volta a seguir o ramo.
	PinCommit(ctx context.Context, app RemoteApp, sha string) error
	// Stop para o app no destino e Start o religa; ambos são idempotentes e só valem com Capabilities().Stop (suspensão de tenant).
	Stop(ctx context.Context, app RemoteApp) error
	Start(ctx context.Context, app RemoteApp) error
}

// PublisherCapabilities diz o que o destino de publicação oferece (contracts/provider-adapters.md, spec 002).
type PublisherCapabilities struct {
	Envs          bool // gerencia variáveis de ambiente
	Restart       bool // reinicia o app aplicando as variáveis novas
	AppLogs       bool // logs de execução
	PinnedCommit  bool // publica um commit fixo (voltar versão)
	DeploymentLog bool // log completo de cada publicação
	Stop          bool // para e religa o app sem apagá-lo
}

// EnvVar é uma variável de ambiente do app; Value nunca é devolvido ao usuário quando IsSecret.
type EnvVar struct {
	Name     string
	Value    string
	IsSecret bool
}

// Etapas legíveis de uma publicação.
const (
	StageQueued    = "queued"
	StageFetching  = "fetching"
	StageBuilding  = "building"
	StageStarting  = "starting"
	StageVerifying = "verifying"
	StageLive      = "live"
	StageFailed    = "failed"
)

// Deployment é uma publicação no destino.
type Deployment struct {
	Ref         string // identificador no destino
	State       string // queued, running, success, failed, cancelled
	Stage       string // uma das etapas acima, ou "" se desconhecida
	FailedStage string // etapa em que falhou (só quando State é failed)
	Commit      string // SHA publicado, quando o destino informa
	StartedAt   time.Time
	FinishedAt  time.Time
}

// IdentityReporter é implementado por adaptadores que sabem o login da conta técnica usada pelo Averitor no provedor.
// Em pushes feitos pelo ambiente de edição (chave de implantação), é essa a conta que o provedor enxerga.
type IdentityReporter interface {
	Identity(ctx context.Context) (string, error)
}

// AccessSpec é a política de acesso de um app no provedor de acesso (Cloudflare Zero Trust): quem pode abrir o host.
type AccessSpec struct {
	Name   string   // nome da aplicação no provedor
	Host   string   // host do app, sem esquema
	Public bool     // qualquer pessoa entra (bypass), sem login
	Emails []string // quem entra quando não é público (minúsculas, sem repetição)
	// Domains libera também qualquer e-mail destes domínios (minúsculas, sem repetição).
	Domains []string
}

// RemoteAccess guarda o que o provedor de acesso criou para um app; vazio = ainda não existe lá.
type RemoteAccess struct{ AppID, PolicyID string }

// AccessProvider cria e mantém a proteção de um host no provedor de acesso; Ensure é idempotente.
type AccessProvider interface {
	Test(ctx context.Context) error
	Ensure(ctx context.Context, spec AccessSpec, cur RemoteAccess) (RemoteAccess, error)
	Remove(ctx context.Context, cur RemoteAccess) error
}
