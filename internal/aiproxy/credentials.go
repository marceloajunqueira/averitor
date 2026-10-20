package aiproxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
)

// ErrCredential é devolvido para qualquer credencial que não vale: malformada, desconhecida, revogada ou vencida.
var ErrCredential = errors.New("credencial de IA inválida")

// Credential é o que o proxy descobre a partir do token.
type Credential struct {
	TenantID    string
	AppID       string
	WorkspaceID string
	AIKeyID     string
}

type cached struct {
	c       *Credential
	expires time.Time
}

// Credentials emite e valida as credenciais dos ambientes. O token tem a forma avt_<12 hex do tenant>_<32 bytes em base64url>; o
// banco guarda só o hash SHA-256 dele. O prefixo do tenant deixa o proxy abrir o banco certo sem consultar a plataforma.
type Credentials struct {
	DB  *db.DB
	TTL time.Duration // validade de uma credencial (padrão 30 dias); ela é revogada ao desligar o ambiente
	// CacheFor é por quanto tempo o proxy confia numa credencial já conferida (padrão 30 s); revogar pelo próprio proxy limpa na hora.
	CacheFor time.Duration
	Now      func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

func (c *Credentials) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// TenantPrefix é o trecho do tenant no token: 12 caracteres hexadecimais derivados do id (não revela o id).
func TenantPrefix(tenantID string) string {
	h := sha256.Sum256([]byte("averitor/ai/" + tenantID))
	return hex.EncodeToString(h[:6])
}

// PrefixOf extrai o prefixo do tenant de um token; ok é falso se o formato não é o esperado.
func PrefixOf(token string) (string, bool) {
	rest, ok := strings.CutPrefix(token, "avt_")
	if !ok {
		return "", false
	}
	prefix, secret, ok := strings.Cut(rest, "_")
	if !ok || len(prefix) != 12 || len(secret) < 32 {
		return "", false
	}
	if _, err := hex.DecodeString(prefix); err != nil {
		return "", false
	}
	return prefix, true
}

// Issue cria a credencial do ambiente e revoga as anteriores dele. O token só existe aqui: quem chama o entrega ao ambiente.
func (c *Credentials) Issue(ctx context.Context, tenantID, appID, workspaceID, keyID string) (string, error) {
	ctx = orgctx.With(ctx, tenantID)
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := "avt_" + TenantPrefix(tenantID) + "_" + base64.RawURLEncoding.EncodeToString(raw)
	ttl := c.TTL
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	now := c.now().UTC()
	tx, err := c.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	stamp := now.Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE ai_credentials SET revoked_at = ? WHERE workspace_id = ? AND revoked_at IS NULL`, stamp, workspaceID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO ai_credentials (token_hash, app_id, workspace_id, ai_key_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		hashToken(token), appID, workspaceID, keyID, stamp, now.Add(ttl).Format(time.RFC3339Nano)); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	c.evictWorkspace(workspaceID)
	return token, nil
}

// RevokeWorkspace revoga as credenciais do ambiente (ao desligá-lo) e vale na hora para este proxy.
func (c *Credentials) RevokeWorkspace(ctx context.Context, tenantID, workspaceID string) error {
	ctx = orgctx.With(ctx, tenantID)
	_, err := c.DB.Write.ExecContext(ctx, `UPDATE ai_credentials SET revoked_at = ? WHERE workspace_id = ? AND revoked_at IS NULL`, c.now().UTC().Format(time.RFC3339Nano), workspaceID)
	c.evictWorkspace(workspaceID)
	return err
}

// RevokeKey revoga as credenciais de todos os ambientes que usam a chave (chave excluída ou trocada).
func (c *Credentials) RevokeKey(ctx context.Context, tenantID, keyID string) error {
	ctx = orgctx.With(ctx, tenantID)
	_, err := c.DB.Write.ExecContext(ctx, `UPDATE ai_credentials SET revoked_at = ? WHERE ai_key_id = ? AND revoked_at IS NULL`, c.now().UTC().Format(time.RFC3339Nano), keyID)
	c.mu.Lock()
	c.cache = nil
	c.mu.Unlock()
	return err
}

func (c *Credentials) evictWorkspace(workspaceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for h, e := range c.cache {
		if e.c.WorkspaceID == workspaceID {
			delete(c.cache, h)
		}
	}
}

// Lookup valida o token no banco do tenant. tenantID vem de quem resolveu o prefixo.
func (c *Credentials) Lookup(ctx context.Context, tenantID, token string) (*Credential, error) {
	h := hashToken(token)
	now := c.now()
	c.mu.Lock()
	if e, ok := c.cache[h]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return e.c, nil
	}
	c.mu.Unlock()

	ctx = orgctx.With(ctx, tenantID)
	var cr Credential
	var expires string
	var revoked sql.NullString
	err := c.DB.Read.QueryRowContext(ctx, `SELECT app_id, workspace_id, ai_key_id, expires_at, revoked_at FROM ai_credentials WHERE token_hash = ?`, h).
		Scan(&cr.AppID, &cr.WorkspaceID, &cr.AIKeyID, &expires, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCredential
	}
	if err != nil {
		return nil, err
	}
	if exp, perr := time.Parse(time.RFC3339Nano, expires); perr != nil || !now.Before(exp) || revoked.Valid {
		return nil, ErrCredential
	}
	cr.TenantID = tenantID
	ttl := c.CacheFor
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cached{}
	}
	c.cache[h] = cached{c: &cr, expires: now.Add(ttl)}
	c.mu.Unlock()
	return &cr, nil
}

// Delivery entrega a credencial ao serviço de ambientes (workspaces.AIProxy): emite ao ligar o ambiente, revoga ao desligar e
// informa o endereço do proxy visto de dentro do ambiente.
type Delivery struct {
	Creds   *Credentials
	BaseURL string // http://averitor-ai:8090/v1
}

// Issue emite a credencial do ambiente.
func (d *Delivery) Issue(ctx context.Context, tenantID, appID, workspaceID, keyID string) (string, error) {
	return d.Creds.Issue(ctx, tenantID, appID, workspaceID, keyID)
}

// RevokeWorkspace revoga as credenciais do ambiente.
func (d *Delivery) RevokeWorkspace(ctx context.Context, tenantID, workspaceID string) error {
	return d.Creds.RevokeWorkspace(ctx, tenantID, workspaceID)
}

// URL é o endereço do proxy para o ambiente.
func (d *Delivery) URL() string { return d.BaseURL }

// InternalURL monta o endereço do proxy dentro da rede de um ambiente a partir de AI_PROXY_ADDR (a porta). O apelido averitor-ai
// é o do Averitor nessa rede.
func InternalURL(listenAddr string) string {
	port := "8090"
	if i := strings.LastIndex(listenAddr, ":"); i >= 0 && i+1 < len(listenAddr) {
		port = listenAddr[i+1:]
	}
	return "http://averitor-ai:" + port + "/v1"
}
