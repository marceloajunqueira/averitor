package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/offsite"
)

// Config é o que um construtor de adaptador recebe de uma conexão.
type Config struct {
	Name    string
	BaseURL string
	Raw     json.RawMessage // configuração completa da conexão
	Token   string          // credencial (nunca registrada em log)
	// Containers (opcional) dá acesso ao Docker local para as capacidades VolumeSource e UsageSource.
	Containers ContainerSource
	// ID, Reload e Persist deixam o adaptador renovar e regravar uma credencial que muda (token de usuário do GitHub App).
	ID      string
	Reload  func(ctx context.Context) (string, error)
	Persist func(ctx context.Context, credentials string) error
}

// Setting lê um campo texto da configuração (por exemplo, serverUuid).
func (c Config) Setting(key string) string {
	var m map[string]any
	if json.Unmarshal(c.Raw, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// ConnectionSource é o que o registro precisa do serviço de conexões.
type ConnectionSource interface {
	Get(ctx context.Context, orgID, id string) (*connections.Connection, error)
	Credentials(ctx context.Context, orgID, id string) (string, error)
	SetCredentials(ctx context.Context, orgID, id, credentials string) error
}

// Registry cria adaptadores a partir de conexões. Novos provedores entram registrando um construtor.
type Registry struct {
	conns ConnectionSource
	repo  map[string]func(Config) (RepoProvider, error)
	pub   map[string]func(Config) (Publisher, error)
	acc   map[string]func(Config) (AccessProvider, error)
	// identity testa uma conexão de login (a descoberta do emissor OIDC); registrado por quem monta o login.
	identity func(ctx context.Context, c connections.Connection, secret string) error
	// backup testa uma conexão de backup externo (acesso ao Google Drive).
	backup func(ctx context.Context, c connections.Connection, secret string) error
	// containers é entregue aos adaptadores de publicação (spec 007).
	containers ContainerSource
}

// SetContainers liga os adaptadores de publicação ao Docker local (backup e monitoramento dos apps publicados).
func (r *Registry) SetContainers(c ContainerSource) { r.containers = c }

// SetBackupTester registra o teste das conexões de backup externo.
func (r *Registry) SetBackupTester(f func(ctx context.Context, c connections.Connection, secret string) error) {
	r.backup = f
}

// SetIdentityTester registra o teste das conexões de login.
func (r *Registry) SetIdentityTester(f func(ctx context.Context, c connections.Connection, secret string) error) {
	r.identity = f
}

// SetSource liga o registro ao serviço de conexões (separado de NewRegistry para permitir que o serviço
// de conexões receba o registro como Tester sem dependência circular na criação).
func (r *Registry) SetSource(c ConnectionSource) { r.conns = c }

// NewRegistry cria um registro vazio.
func NewRegistry(conns ConnectionSource) *Registry {
	return &Registry{conns: conns, repo: map[string]func(Config) (RepoProvider, error){}, pub: map[string]func(Config) (Publisher, error){}, acc: map[string]func(Config) (AccessProvider, error){}}
}

func (r *Registry) RegisterRepo(provider string, f func(Config) (RepoProvider, error)) {
	r.repo[provider] = f
}
func (r *Registry) RegisterPublisher(provider string, f func(Config) (Publisher, error)) {
	r.pub[provider] = f
}

// RegisterAccess registra o construtor de um provedor de acesso (por exemplo, "cloudflare").
func (r *Registry) RegisterAccess(provider string, f func(Config) (AccessProvider, error)) {
	r.acc[provider] = f
}

// Access devolve o adaptador do provedor de acesso da conexão.
func (r *Registry) Access(ctx context.Context, orgID, connID string) (AccessProvider, error) {
	c, tok, err := r.load(ctx, orgID, connID)
	if err != nil {
		return nil, err
	}
	f, ok := r.acc[c.Provider]
	if !ok {
		return nil, fmt.Errorf("provedor de acesso %q não está disponível", c.Provider)
	}
	return f(toConfig(*c, tok))
}

func toConfig(c connections.Connection, token string) Config {
	var base struct {
		BaseURL string `json:"baseUrl"`
	}
	_ = json.Unmarshal(c.Config, &base)
	return Config{Name: c.Name, BaseURL: strings.TrimRight(base.BaseURL, "/"), Raw: c.Config, Token: token}
}

func (r *Registry) bind(cfg Config, orgID, id string) Config {
	cfg.ID = id
	cfg.Reload = func(ctx context.Context) (string, error) { return r.conns.Credentials(ctx, orgID, id) }
	cfg.Persist = func(ctx context.Context, v string) error { return r.conns.SetCredentials(ctx, orgID, id, v) }
	return cfg
}

func (r *Registry) load(ctx context.Context, orgID, id string) (*connections.Connection, string, error) {
	c, err := r.conns.Get(ctx, orgID, id)
	if err != nil {
		return nil, "", err
	}
	tok, err := r.conns.Credentials(ctx, orgID, id)
	return c, tok, err
}

// Repo devolve o adaptador de origem da conexão.
func (r *Registry) Repo(ctx context.Context, orgID, connID string) (RepoProvider, error) {
	c, tok, err := r.load(ctx, orgID, connID)
	if err != nil {
		return nil, err
	}
	f, ok := r.repo[c.Provider]
	if !ok {
		return nil, fmt.Errorf("provedor de origem %q não está disponível", c.Provider)
	}
	return f(r.bind(toConfig(*c, tok), orgID, c.ID))
}

// Publisher devolve o adaptador de publicação da conexão.
func (r *Registry) Publisher(ctx context.Context, orgID, connID string) (Publisher, error) {
	c, tok, err := r.load(ctx, orgID, connID)
	if err != nil {
		return nil, err
	}
	f, ok := r.pub[c.Provider]
	if !ok {
		return nil, fmt.Errorf("provedor de publicação %q não está disponível", c.Provider)
	}
	cfg := toConfig(*c, tok)
	cfg.Containers = r.containers
	return f(cfg)
}

// Test implementa connections.Tester: monta o adaptador da conexão e chama Test.
func (r *Registry) Test(ctx context.Context, c connections.Connection, credentials string) error {
	cfg := r.bind(toConfig(c, credentials), c.OrgID, c.ID)
	switch c.Kind {
	case connections.KindRepo:
		f, ok := r.repo[c.Provider]
		if !ok {
			return fmt.Errorf("provedor de origem %q não está disponível", c.Provider)
		}
		p, err := f(cfg)
		if err != nil {
			return err
		}
		return p.Test(ctx)
	case connections.KindPublisher:
		f, ok := r.pub[c.Provider]
		if !ok {
			return fmt.Errorf("provedor de publicação %q não está disponível", c.Provider)
		}
		p, err := f(cfg)
		if err != nil {
			return err
		}
		return p.Test(ctx)
	case connections.KindAccess:
		f, ok := r.acc[c.Provider]
		if !ok {
			return fmt.Errorf("provedor de acesso %q não está disponível", c.Provider)
		}
		p, err := f(cfg)
		if err != nil {
			return err
		}
		return p.Test(ctx)
	case connections.KindIdentity:
		if r.identity == nil {
			return fmt.Errorf("teste de login não está disponível")
		}
		if err := r.identity(ctx, c, credentials); err != nil {
			return &Error{Code: CodeUnreachable, Provider: c.Provider, Op: "test", Err: err}
		}
		return nil
	case connections.KindBackup:
		if r.backup == nil {
			return fmt.Errorf("teste de backup externo não está disponível")
		}
		err := r.backup(ctx, c, credentials)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, offsite.ErrCredentials):
			return &Error{Code: CodeCredentialsInvalid, Provider: c.Provider, Op: "test", Err: err}
		case errors.Is(err, offsite.ErrServiceAccountQuota):
			return &Error{Code: CodeServiceAccountQuota, Provider: c.Provider, Op: "test", Err: err}
		case errors.Is(err, offsite.ErrBucket):
			return &connections.FieldError{Field: "bucket"}
		case errors.Is(err, offsite.ErrFolder):
			return &connections.FieldError{Field: "folderId"}
		}
		return &Error{Code: CodeUnreachable, Provider: c.Provider, Op: "test", Err: err}
	}
	return fmt.Errorf("tipo de conexão %q não pode ser testado", c.Kind)
}

// SyncTeam implementa areas.TeamSyncer: alinha a equipe da área no provedor com os e-mails dos membros.
func (r *Registry) SyncTeam(ctx context.Context, orgID, connID, remoteOrg, teamID string, emails []string) error {
	repo, err := r.Repo(ctx, orgID, connID)
	if err != nil {
		return err
	}
	if !repo.Capabilities().MirrorsAreas {
		return nil
	}
	members := make([]Member, 0, len(emails))
	for _, e := range emails {
		members = append(members, Member{Email: e})
	}
	return repo.SyncMembers(ctx, RemoteArea{Org: remoteOrg, TeamID: teamID}, members)
}
