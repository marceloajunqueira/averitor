package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// ErrNoSession indica cookie ausente, inválido, adulterado ou expirado.
var ErrNoSession = errors.New("sessão inválida ou expirada")

// Sessions guarda o estado das sessões no SQLite; o cookie carrega só um id aleatório assinado.
type Sessions struct {
	db      *db.DB
	key     []byte
	keyFunc func(ctx context.Context) []byte
	ttl     time.Duration
	now     func() time.Time
}

// NewSessions deriva a chave de assinatura da chave mestra; ttl é a duração da sessão.
func NewSessions(d *db.DB, masterKey []byte, ttl time.Duration) *Sessions {
	return &Sessions{db: d, key: LegacySessionKey(masterKey), ttl: ttl, now: time.Now}
}

// LegacySessionKey é a chave de assinatura das instalações anteriores à spec 004 (derivada da chave mestra pura); o tenant
// `legacy` a mantém para que as sessões já abertas continuem valendo.
func LegacySessionKey(masterKey []byte) []byte {
	sum := sha256.Sum256(append([]byte("averitor/session/"), masterKey...))
	return sum[:]
}

// TenantSessionKey deriva a chave de assinatura das sessões de um tenant a partir da chave que o Keyring deriva para ele:
// uma sessão assinada para um tenant nunca valida em outro.
func TenantSessionKey(tenantKey []byte) []byte {
	sum := sha256.Sum256(append([]byte("averitor/session/tenant/"), tenantKey...))
	return sum[:]
}

// WithKeyFunc faz a assinatura usar a chave que f devolve para o contexto (a do tenant), em vez da chave única.
func (s *Sessions) WithKeyFunc(f func(ctx context.Context) []byte) *Sessions {
	s.keyFunc = f
	return s
}

func (s *Sessions) sign(ctx context.Context, id []byte) []byte {
	key := s.key
	if s.keyFunc != nil {
		key = s.keyFunc(ctx)
	}
	m := hmac.New(sha256.New, key)
	m.Write(id)
	return m.Sum(nil)
}

func hashID(id []byte) string {
	h := sha256.Sum256(id)
	return hex.EncodeToString(h[:])
}

// Create abre uma sessão e devolve o valor do cookie e o instante de expiração.
func (s *Sessions) Create(ctx context.Context, userID, userAgent string) (string, time.Time, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	exp := now.Add(s.ttl)
	if _, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, created_at, expires_at, user_agent) VALUES (?, ?, ?, ?, ?)`,
		hashID(id), userID, now.Format(time.RFC3339Nano), exp.Format(time.RFC3339Nano), truncate(userAgent, 200)); err != nil {
		return "", time.Time{}, err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(id) + "." + enc.EncodeToString(s.sign(ctx, id)), exp, nil
}

// CreateSupport abre uma sessão de suporte da plataforma para o usuário virtual do tenant; ela vale até expires (o fim da
// sessão de suporte registrada na central) e só continua válida enquanto a central a mantiver.
func (s *Sessions) CreateSupport(ctx context.Context, userID, supportSessionID string, expires time.Time) (string, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	now := s.now().UTC()
	if _, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, created_at, expires_at, user_agent, support_session_id) VALUES (?, ?, ?, ?, 'suporte', ?)`,
		hashID(id), userID, now.Format(time.RFC3339Nano), expires.UTC().Format(time.RFC3339Nano), supportSessionID); err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(id) + "." + enc.EncodeToString(s.sign(ctx, id)), nil
}

func (s *Sessions) parse(ctx context.Context, cookie string) ([]byte, error) {
	idPart, sigPart, ok := strings.Cut(cookie, ".")
	if !ok {
		return nil, ErrNoSession
	}
	enc := base64.RawURLEncoding
	id, err1 := enc.DecodeString(idPart)
	sig, err2 := enc.DecodeString(sigPart)
	if err1 != nil || err2 != nil || len(id) != 32 || !hmac.Equal(sig, s.sign(ctx, id)) {
		return nil, ErrNoSession
	}
	return id, nil
}

// Lookup devolve o id do usuário dono da sessão (as sessões de suporte da plataforma não valem aqui: veja LookupFull).
func (s *Sessions) Lookup(ctx context.Context, cookie string) (string, error) {
	userID, supportID, err := s.LookupFull(ctx, cookie)
	if supportID != "" {
		return "", ErrNoSession // a sessão de suporte só vale pelo Authenticator, que a confere com a central
	}
	return userID, err
}

// LookupFull devolve também o id da sessão de suporte da plataforma, quando a sessão é de suporte ("" nas demais).
func (s *Sessions) LookupFull(ctx context.Context, cookie string) (userID, supportSessionID string, err error) {
	id, err := s.parse(ctx, cookie)
	if err != nil {
		return "", "", err
	}
	var expires string
	err = s.db.Read.QueryRowContext(ctx, `SELECT user_id, expires_at, COALESCE(support_session_id, '') FROM sessions WHERE id = ?`, hashID(id)).Scan(&userID, &expires, &supportSessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNoSession
	}
	if err != nil {
		return "", "", err
	}
	exp, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !s.now().Before(exp) {
		return "", "", ErrNoSession
	}
	return userID, supportSessionID, nil
}

// Delete encerra a sessão do cookie.
func (s *Sessions) Delete(ctx context.Context, cookie string) error {
	id, err := s.parse(ctx, cookie)
	if err != nil {
		return nil
	}
	_, err = s.db.Write.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, hashID(id))
	return err
}

// DeleteForUser encerra todas as sessões de um usuário (usado ao revogar acesso).
func (s *Sessions) DeleteForUser(ctx context.Context, userID string) error {
	_, err := s.db.Write.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

// PurgeExpired apaga sessões vencidas.
func (s *Sessions) PurgeExpired(ctx context.Context) error {
	_, err := s.db.Write.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, s.now().UTC().Format(time.RFC3339Nano))
	return err
}

func truncate(v string, n int) string {
	if len(v) > n {
		return v[:n]
	}
	return v
}
