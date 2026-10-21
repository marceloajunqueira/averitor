package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/providers/repo/github"
)

// ErrNoLogin indica que o provedor de login pedido não existe.
var ErrNoLogin = errors.New("provedor de login não encontrado")

// LoginOption é uma forma de entrar listada na tela de login.
type LoginOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Preset string `json:"preset,omitempty"` // marca do provedor (google, microsoft...), para o botão mostrar o logotipo
}

// Logins entrega os provedores de login da organização.
type Logins interface {
	Options(ctx context.Context, orgID string) ([]LoginOption, error)
	// Provider devolve o provedor e os domínios de e-mail autorizados a entrar por ele (vazio = sem restrição de domínio: no portal só entra quem já está cadastrado).
	Provider(ctx context.Context, orgID, id string) (IdentityProvider, []string, error)
}

// StaticLogins é um único provedor fixo; serve a testes e a instalações sem conexões de login.
type StaticLogins struct {
	IDP     IdentityProvider
	Domains func(ctx context.Context, orgID string) ([]string, error)
}

func (s StaticLogins) Options(context.Context, string) ([]LoginOption, error) {
	return []LoginOption{{ID: "default", Name: "Login"}}, nil
}

func (s StaticLogins) Provider(ctx context.Context, orgID, id string) (IdentityProvider, []string, error) {
	if id != "default" {
		return nil, nil, ErrNoLogin
	}
	if s.Domains == nil {
		return s.IDP, nil, nil
	}
	d, err := s.Domains(ctx, orgID)
	return s.IDP, d, err
}

// ConnectionSource é o que ConnLogins precisa do serviço de conexões.
type ConnectionSource interface {
	List(ctx context.Context, orgID, kind string) ([]connections.Connection, error)
	Get(ctx context.Context, orgID, id string) (*connections.Connection, error)
	Credentials(ctx context.Context, orgID, id string) (string, error)
	Create(ctx context.Context, orgID string, in connections.Input) (*connections.Connection, error)
}

// identityConfig é a configuração de uma conexão de login OIDC.
type identityConfig struct {
	Enabled             *bool    `json:"enabled"` // ausente = ligado
	BaseURL             string   `json:"baseUrl"` // só no login com GitHub: endereço da API
	Issuer              string   `json:"issuer"`
	ClientID            string   `json:"clientId"`
	Preset              string   `json:"preset"`
	AllowedEmailDomains []string `json:"allowedEmailDomains"`
	// GitAccess guarda o token OAuth de quem entra, para o ambiente de edição enviar ao Gitea em nome da pessoa.
	GitAccess bool `json:"gitAccess"`
}

func parseIdentity(c connections.Connection) (identityConfig, error) {
	var cfg identityConfig
	if err := json.Unmarshal(c.Config, &cfg); err != nil {
		return cfg, err
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	return cfg, nil
}

func (c identityConfig) enabled() bool { return c.Enabled == nil || *c.Enabled }

// GitAccessEnabled diz se a organização tem algum login ligado que guarda o token OAuth da pessoa para o git.
func GitAccessEnabled(ctx context.Context, conns ConnectionSource, orgID string) bool {
	list, err := conns.List(ctx, orgID, connections.KindIdentity)
	if err != nil {
		return false
	}
	for _, c := range list {
		if cfg, err := parseIdentity(c); err == nil && cfg.enabled() && cfg.GitAccess && c.Provider == "oidc" {
			return true
		}
	}
	return false
}

const discoveryTimeout = 15 * time.Second

// ConnLogins monta os provedores de login a partir das conexões do tipo identity (OIDC).
type ConnLogins struct {
	Conns       ConnectionSource
	RedirectURL string // endereço de retorno do Averitor (/auth/callback)
	// RedirectFor devolve o endereço de retorno do tenant do contexto (multi-tenant: cada tenant tem o próprio subdomínio);
	// sem ele vale RedirectURL.
	RedirectFor func(ctx context.Context) string
	// ForApps marca a instância do login dos apps publicados (retorno em /apps-auth/callback, sem guardar o token do Git).
	ForApps bool

	mu    sync.Mutex
	cache map[string]cachedIDP
}

type cachedIDP struct {
	fingerprint string
	idp         IdentityProvider
}

func (l *ConnLogins) Options(ctx context.Context, orgID string) ([]LoginOption, error) {
	list, err := l.Conns.List(ctx, orgID, connections.KindIdentity)
	if err != nil {
		return nil, err
	}
	out := make([]LoginOption, 0, len(list))
	for _, c := range list {
		cfg, _ := parseIdentity(c)
		if !cfg.enabled() {
			continue
		}
		out = append(out, LoginOption{ID: c.ID, Name: c.Name, Preset: cfg.Preset})
	}
	return out, nil
}

func (l *ConnLogins) Provider(ctx context.Context, orgID, id string) (IdentityProvider, []string, error) {
	c, err := l.Conns.Get(ctx, orgID, id)
	if errors.Is(err, connections.ErrNotFound) || (err == nil && c.Kind != connections.KindIdentity) {
		return nil, nil, ErrNoLogin
	}
	if err != nil {
		return nil, nil, err
	}
	cfg, err := parseIdentity(*c)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.enabled() {
		return nil, nil, ErrNoLogin
	}
	secret, err := l.Conns.Credentials(ctx, orgID, id)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256([]byte(secret))
	keep := cfg.GitAccess && !l.ForApps
	redirect := l.RedirectURL
	if l.RedirectFor != nil {
		redirect = l.RedirectFor(ctx)
	}
	fp := redirect + "|" + c.Provider + "|" + cfg.Issuer + "|" + cfg.BaseURL + "|" + cfg.ClientID + "|" + hex.EncodeToString(sum[:]) + "|" + fmt.Sprint(keep)

	l.mu.Lock()
	defer l.mu.Unlock()
	if hit, ok := l.cache[id]; ok && hit.fingerprint == fp {
		return hit.idp, cfg.AllowedEmailDomains, nil
	}
	var idp IdentityProvider
	if c.Provider == "github" {
		idp = NewGitHubOAuth(cfg.ClientID, secret, cfg.BaseURL, redirect)
	} else {
		dctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
		defer cancel()
		o, err := NewOIDC(dctx, config.OIDC{Issuer: cfg.Issuer, ClientID: cfg.ClientID, ClientSecret: secret}, redirect)
		if err != nil {
			return nil, nil, err
		}
		o.AssumeVerified = cfg.Preset == "microsoft"
		o.KeepToken = keep
		idp = o
	}
	if l.cache == nil {
		l.cache = map[string]cachedIDP{}
	}
	l.cache[id] = cachedIDP{fingerprint: fp, idp: idp}
	return idp, cfg.AllowedEmailDomains, nil
}

// EnsureDefault cria o provedor de login inicial a partir da instalação (variáveis de ambiente) quando a
// organização ainda não tem nenhum; domains são os domínios de e-mail que antes ficavam nas configurações.
func (l *ConnLogins) EnsureDefault(ctx context.Context, orgID string, cfg config.OIDC, domains []string) error {
	list, err := l.Conns.List(ctx, orgID, connections.KindIdentity)
	if err != nil || len(list) > 0 {
		return err
	}
	if domains == nil {
		domains = []string{}
	}
	raw, err := json.Marshal(identityConfig{Issuer: cfg.Issuer, ClientID: cfg.ClientID, AllowedEmailDomains: domains})
	if err != nil {
		return err
	}
	_, err = l.Conns.Create(ctx, orgID, connections.Input{
		Kind: connections.KindIdentity, Provider: "oidc", Name: "Login padrão", Config: raw, Credentials: cfg.ClientSecret,
	})
	return err
}

// TestIdentity confere se o emissor OIDC da conexão responde e publica a descoberta.
func TestIdentity(ctx context.Context, c connections.Connection, _ string) error {
	cfg, err := parseIdentity(c)
	if err != nil {
		return err
	}
	if c.Provider == "github" {
		return testGitHubReachable(ctx, cfg.BaseURL)
	}
	dctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	if _, err := oidc.NewProvider(dctx, cfg.Issuer); err != nil {
		return fmt.Errorf("descobrir emissor OIDC: %w", err)
	}
	return nil
}

// testGitHubReachable confere que a API do GitHub responde; o segredo do cliente só é provado em um login real.
func testGitHubReachable(ctx context.Context, apiBase string) error {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, github.APIBase(apiBase)+"/meta", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("o GitHub não respondeu")
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("o GitHub respondeu com o status %d", resp.StatusCode)
	}
	return nil
}
