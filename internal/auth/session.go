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

	"github.com/craftero/craftero/internal/db"
)

// ErrNoSession indica cookie ausente, inválido, adulterado ou expirado.
var ErrNoSession = errors.New("sessão inválida ou expirada")

// Sessions guarda o estado das sessões no SQLite; o cookie carrega só um id aleatório assinado.
type Sessions struct {
	db  *db.DB
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewSessions deriva a chave de assinatura da chave mestra; ttl é a duração da sessão.
func NewSessions(d *db.DB, masterKey []byte, ttl time.Duration) *Sessions {
	sum := sha256.Sum256(append([]byte("craftero/session/"), masterKey...))
	return &Sessions{db: d, key: sum[:], ttl: ttl, now: time.Now}
}

func (s *Sessions) sign(id []byte) []byte {
	m := hmac.New(sha256.New, s.key)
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
	return enc.EncodeToString(id) + "." + enc.EncodeToString(s.sign(id)), exp, nil
}

func (s *Sessions) parse(cookie string) ([]byte, error) {
	idPart, sigPart, ok := strings.Cut(cookie, ".")
	if !ok {
		return nil, ErrNoSession
	}
	enc := base64.RawURLEncoding
	id, err1 := enc.DecodeString(idPart)
	sig, err2 := enc.DecodeString(sigPart)
	if err1 != nil || err2 != nil || len(id) != 32 || !hmac.Equal(sig, s.sign(id)) {
		return nil, ErrNoSession
	}
	return id, nil
}

// Lookup devolve o id do usuário dono da sessão.
func (s *Sessions) Lookup(ctx context.Context, cookie string) (string, error) {
	id, err := s.parse(cookie)
	if err != nil {
		return "", err
	}
	var userID, expires string
	err = s.db.Read.QueryRowContext(ctx, `SELECT user_id, expires_at FROM sessions WHERE id = ?`, hashID(id)).Scan(&userID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSession
	}
	if err != nil {
		return "", err
	}
	exp, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil || !s.now().Before(exp) {
		return "", ErrNoSession
	}
	return userID, nil
}

// Delete encerra a sessão do cookie.
func (s *Sessions) Delete(ctx context.Context, cookie string) error {
	id, err := s.parse(cookie)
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
