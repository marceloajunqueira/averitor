// Package providers define as interfaces dos adaptadores de origem de repositório e de destino de
// publicação e o registro que os cria a partir das conexões (contracts/provider-adapters.md).
package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/craftero/craftero/internal/api/apierr"
)

// Códigos estáveis dos erros de provedor.
const (
	CodeUnreachable        = "provider.unreachable"
	CodeCredentialsInvalid = "provider.credentials_invalid"
	CodeConflict           = "provider.conflict"
	CodeNotFound           = "provider.not_found"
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

// AreaRef identifica uma área do Craftero.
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
	// AppID é o id do app no Craftero; marca o app criado no destino para reconhecer sobras de apps já excluídos.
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
}
