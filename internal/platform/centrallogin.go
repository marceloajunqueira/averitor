package platform

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

// ErrNoCentralSession indica cookie ausente, inválido, adulterado, expirado ou de alguém que deixou de ser super admin.
var ErrNoCentralSession = errors.New("sessão da central inválida ou expirada")

// ErrNoCentralLogin indica que a central ainda não tem provedor de login ativo.
var ErrNoCentralLogin = errors.New("a central não tem provedor de login ativo")

// CentralCookieName é o cookie da sessão da central (só existe no host da central).
const CentralCookieName = "averitor_central"

// CentralLoginConfig é o provedor OIDC da central; o segredo nunca sai daqui.
type CentralLoginConfig struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"` // só na entrada; a leitura devolve HasSecret
	HasSecret    bool   `json:"hasSecret"`
	Enabled      bool   `json:"enabled"`
}

// ProviderFactory monta o provedor de login a partir da configuração (auth.NewOIDC em produção).
type ProviderFactory func(ctx context.Context, cfg config.OIDC, redirectURL string) (auth.IdentityProvider, error)

// CentralLogin guarda o provedor de login da central e as sessões dos super admins.
type CentralLogin struct {
	DB          *db.DB
	Keyring     *secrets.Keyring
	Admins      *SuperAdmins
	RedirectURL string // {PUBLIC_URL}/central/auth/callback
	TTL         time.Duration
	Factory     ProviderFactory
	Now         func() time.Time

	mu    sync.Mutex
	cache *cachedProvider
}

type cachedProvider struct {
	key string
	p   auth.IdentityProvider
}

func (c *CentralLogin) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *CentralLogin) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return 12 * time.Hour
}

func (c *CentralLogin) sealer() secrets.Sealer { return c.Keyring.Platform() }

// Config devolve o provedor cadastrado (sem o segredo); o zero valor quando não há.
func (c *CentralLogin) Config(ctx context.Context) (CentralLoginConfig, error) {
	var raw string
	var enc []byte
	var enabled int
	err := c.DB.Read.QueryRowContext(ctx, `SELECT config, secret_enc, enabled FROM central_login WHERE id = 1`).Scan(&raw, &enc, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return CentralLoginConfig{}, nil
	}
	if err != nil {
		return CentralLoginConfig{}, err
	}
	var cfg CentralLoginConfig
	_ = json.Unmarshal([]byte(raw), &cfg)
	cfg.ClientSecret, cfg.HasSecret, cfg.Enabled = "", len(enc) > 0, enabled == 1
	return cfg, nil
}

// SetConfig grava o provedor. ClientSecret vazio mantém o segredo atual.
func (c *CentralLogin) SetConfig(ctx context.Context, in CentralLoginConfig) error {
	in.Issuer = strings.TrimRight(strings.TrimSpace(in.Issuer), "/")
	in.ClientID = strings.TrimSpace(in.ClientID)
	if in.Issuer == "" || in.ClientID == "" {
		return errors.New("informe o emissor e o identificador do cliente")
	}
	var enc []byte
	if in.ClientSecret != "" {
		var err error
		if enc, err = c.sealer().Seal(ctx, []byte(in.ClientSecret)); err != nil {
			return err
		}
	} else {
		_ = c.DB.Read.QueryRowContext(ctx, `SELECT secret_enc FROM central_login WHERE id = 1`).Scan(&enc)
		if len(enc) == 0 {
			return errors.New("informe o segredo do cliente")
		}
	}
	raw, _ := json.Marshal(map[string]string{"issuer": in.Issuer, "clientId": in.ClientID})
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	_, err := c.DB.Write.ExecContext(ctx,
		`INSERT INTO central_login (id, kind, config, secret_enc, enabled) VALUES (1, 'oidc', ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET config = excluded.config, secret_enc = excluded.secret_enc, enabled = excluded.enabled`,
		string(raw), enc, enabled)
	c.mu.Lock()
	c.cache = nil
	c.mu.Unlock()
	return err
}

// Active diz se há provedor de login ativo (enquanto não há, só o token de primeiro acesso entra).
func (c *CentralLogin) Active(ctx context.Context) bool {
	cfg, err := c.Config(ctx)
	return err == nil && cfg.Enabled && cfg.Issuer != "" && cfg.HasSecret
}

// Provider devolve o provedor de login da central (descobre o emissor na primeira vez e guarda em cache).
func (c *CentralLogin) Provider(ctx context.Context) (auth.IdentityProvider, error) {
	return c.provider(ctx, true)
}

// Test monta o provedor cadastrado mesmo desligado, para validar a configuração antes de ativá-la.
func (c *CentralLogin) Test(ctx context.Context) error {
	_, err := c.provider(ctx, false)
	return err
}

func (c *CentralLogin) provider(ctx context.Context, needEnabled bool) (auth.IdentityProvider, error) {
	var raw string
	var enc []byte
	var enabled int
	err := c.DB.Read.QueryRowContext(ctx, `SELECT config, secret_enc, enabled FROM central_login WHERE id = 1`).Scan(&raw, &enc, &enabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && needEnabled && enabled != 1) {
		return nil, ErrNoCentralLogin
	}
	if err != nil {
		return nil, err
	}
	key := raw + "\x00" + hex.EncodeToString(enc)
	c.mu.Lock()
	if c.cache != nil && c.cache.key == key {
		p := c.cache.p
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()
	var cfg CentralLoginConfig
	_ = json.Unmarshal([]byte(raw), &cfg)
	secret, err := c.sealer().Open(ctx, enc)
	if err != nil {
		return nil, err
	}
	factory := c.Factory
	if factory == nil {
		factory = func(ctx context.Context, cfg config.OIDC, redirect string) (auth.IdentityProvider, error) {
			return auth.NewOIDC(ctx, cfg, redirect)
		}
	}
	p, err := factory(ctx, config.OIDC{Issuer: cfg.Issuer, ClientID: cfg.ClientID, ClientSecret: string(secret)}, c.RedirectURL)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cache = &cachedProvider{key: key, p: p}
	c.mu.Unlock()
	return p, nil
}

func (c *CentralLogin) key() []byte {
	sum := sha256.Sum256(append([]byte("averitor/central/session/"), c.Keyring.PlatformKey()...))
	return sum[:]
}

func (c *CentralLogin) sign(id []byte) []byte {
	m := hmac.New(sha256.New, c.key())
	m.Write(id)
	return m.Sum(nil)
}

func hashSessionID(id []byte) string {
	h := sha256.Sum256(id)
	return hex.EncodeToString(h[:])
}

// CreateSession abre a sessão de um super admin e devolve o valor do cookie e a validade.
func (c *CentralLogin) CreateSession(ctx context.Context, email, userAgent string) (string, time.Time, error) {
	e, err := NormalizeEmail(email)
	if err != nil || !c.Admins.IsSuperAdmin(ctx, e) {
		return "", time.Time{}, ErrNoCentralSession
	}
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return "", time.Time{}, err
	}
	now := c.now().UTC()
	exp := now.Add(c.ttl())
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	if _, err := c.DB.Write.ExecContext(ctx, `INSERT INTO central_sessions (id, email, created_at, expires_at, user_agent) VALUES (?, ?, ?, ?, ?)`,
		hashSessionID(id), e, now.Format(time.RFC3339Nano), exp.Format(time.RFC3339Nano), userAgent); err != nil {
		return "", time.Time{}, err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(id) + "." + enc.EncodeToString(c.sign(id)), exp, nil
}

func (c *CentralLogin) parse(cookie string) ([]byte, error) {
	idPart, sigPart, ok := strings.Cut(cookie, ".")
	if !ok {
		return nil, ErrNoCentralSession
	}
	enc := base64.RawURLEncoding
	id, err1 := enc.DecodeString(idPart)
	sig, err2 := enc.DecodeString(sigPart)
	if err1 != nil || err2 != nil || len(id) != 32 || !hmac.Equal(sig, c.sign(id)) {
		return nil, ErrNoCentralSession
	}
	return id, nil
}

// Lookup devolve o super admin dono da sessão; a sessão de quem deixou de ser super admin não vale.
func (c *CentralLogin) Lookup(ctx context.Context, cookie string) (*SuperAdmin, error) {
	id, err := c.parse(cookie)
	if err != nil {
		return nil, err
	}
	var email, expires string
	err = c.DB.Read.QueryRowContext(ctx, `SELECT email, expires_at FROM central_sessions WHERE id = ?`, hashSessionID(id)).Scan(&email, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoCentralSession
	}
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !c.now().Before(exp) {
		return nil, ErrNoCentralSession
	}
	a, err := c.Admins.Get(ctx, email)
	if err != nil {
		return nil, ErrNoCentralSession
	}
	return a, nil
}

// DeleteSession encerra a sessão do cookie.
func (c *CentralLogin) DeleteSession(ctx context.Context, cookie string) error {
	id, err := c.parse(cookie)
	if err != nil {
		return nil
	}
	_, err = c.DB.Write.ExecContext(ctx, `DELETE FROM central_sessions WHERE id = ?`, hashSessionID(id))
	return err
}

// PurgeExpired apaga as sessões vencidas.
func (c *CentralLogin) PurgeExpired(ctx context.Context) error {
	_, err := c.DB.Write.ExecContext(ctx, `DELETE FROM central_sessions WHERE expires_at < ?`, c.now().UTC().Format(time.RFC3339Nano))
	return err
}
