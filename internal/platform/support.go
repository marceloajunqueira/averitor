package platform

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Erros da sessão de suporte.
var (
	ErrSupportTicketInvalid = errors.New("support.ticket_invalid")
	ErrSupportTenantState   = errors.New("support.tenant_not_active")
)

// supportTicketTTL é por quanto o ticket de uso único vale depois de gerado.
const supportTicketTTL = 120 * time.Second

// touchEvery limita a gravação de last_seen_at: a atividade só é registrada se a última marca tem mais que isto.
const touchEvery = time.Minute

// Support guarda as sessões de suporte (spec 004): um super admin entra no portal de um tenant com um ticket de uso único.
// A sessão vence por inatividade (30 min) e por tempo total (4 h), configuráveis em platform_settings, e pode ser encerrada
// por quem a abriu ou por outro super admin.
type Support struct {
	DB  *db.DB
	Now func() time.Time
}

func (s *Support) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func ticketHash(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Start abre uma sessão de suporte no tenant ativo e devolve o id dela, o ticket (que só aparece aqui) e quando ela vence.
func (s *Support) Start(ctx context.Context, tenantID, superAdminEmail, reason string) (sessionID, ticket string, expires time.Time, err error) {
	var state string
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT state FROM tenants WHERE id = ?`, tenantID).Scan(&state); errors.Is(err, sql.ErrNoRows) {
		return "", "", time.Time{}, ErrTenantNotFound
	} else if err != nil {
		return "", "", time.Time{}, err
	}
	if state != StateActive {
		return "", "", time.Time{}, ErrSupportTenantState
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", time.Time{}, err
	}
	ticket = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now().UTC()
	expires = now.Add(time.Duration(IntSetting(ctx, s.DB, SettingSupportMaxHours)) * time.Hour)
	sessionID = db.NewID()
	_, err = s.DB.Write.ExecContext(ctx, `
		INSERT INTO support_sessions (id, tenant_id, super_admin_email, reason, started_at, last_seen_at, expires_at, ticket_hash, ticket_expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, tenantID, superAdminEmail, reason, ts(now), ts(now), ts(expires), ticketHash(ticket), ts(now.Add(supportTicketTTL)))
	return sessionID, ticket, expires, err
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// Redeem troca o ticket por uma sessão de suporte do tenant: uso único, 120 s de validade, só no tenant para o qual foi emitido
// e só se a sessão ainda não terminou. Devolve o id, o e-mail do super admin e quando a sessão vence.
func (s *Support) Redeem(ctx context.Context, tenantID, ticket string) (sessionID, email string, expires time.Time, err error) {
	now := s.now().UTC()
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer tx.Rollback()
	var ticketExp, exp string
	var used, ended *string
	err = tx.QueryRowContext(ctx, `SELECT id, super_admin_email, ticket_expires_at, expires_at, ticket_used_at, ended_at FROM support_sessions
		WHERE ticket_hash = ? AND tenant_id = ?`, ticketHash(ticket), tenantID).Scan(&sessionID, &email, &ticketExp, &exp, &used, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", time.Time{}, ErrSupportTicketInvalid
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	te, _ := time.Parse(time.RFC3339Nano, ticketExp)
	expires, _ = time.Parse(time.RFC3339Nano, exp)
	if used != nil || ended != nil || !now.Before(te) || !now.Before(expires) {
		return "", "", time.Time{}, ErrSupportTicketInvalid
	}
	if _, err := tx.ExecContext(ctx, `UPDATE support_sessions SET ticket_used_at = ?, last_seen_at = ? WHERE id = ?`, ts(now), ts(now), sessionID); err != nil {
		return "", "", time.Time{}, err
	}
	return sessionID, email, expires, tx.Commit()
}

// Alive diz se a sessão de suporte segue válida no tenant (não terminou, não passou do prazo nem da inatividade) e devolve o
// e-mail do super admin. Cada consulta válida renova a marca de atividade (no máximo uma gravação por minuto).
func (s *Support) Alive(ctx context.Context, tenantID, sessionID string) (string, bool) {
	var email, exp, seen string
	var ended *string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT super_admin_email, expires_at, last_seen_at, ended_at FROM support_sessions WHERE id = ? AND tenant_id = ?`,
		sessionID, tenantID).Scan(&email, &exp, &seen, &ended)
	if err != nil || ended != nil {
		return "", false
	}
	now := s.now().UTC()
	e, _ := time.Parse(time.RFC3339Nano, exp)
	ls, _ := time.Parse(time.RFC3339Nano, seen)
	idle := time.Duration(IntSetting(ctx, s.DB, SettingSupportIdleMin)) * time.Minute
	if !now.Before(e) || now.Sub(ls) >= idle {
		return "", false
	}
	if now.Sub(ls) >= touchEvery {
		_, _ = s.DB.Write.ExecContext(ctx, `UPDATE support_sessions SET last_seen_at = ? WHERE id = ?`, ts(now), sessionID)
	}
	return email, true
}

// End encerra a sessão (idempotente) e devolve o tenant dela; by é quem encerrou.
func (s *Support) End(ctx context.Context, sessionID, by string) (tenantID string, err error) {
	err = s.DB.Read.QueryRowContext(ctx, `SELECT tenant_id FROM support_sessions WHERE id = ?`, sessionID).Scan(&tenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrTenantNotFound
	}
	if err != nil {
		return "", err
	}
	_, err = s.DB.Write.ExecContext(ctx, `UPDATE support_sessions SET ended_at = ?, ended_by = ? WHERE id = ? AND ended_at IS NULL`, ts(s.now()), by, sessionID)
	return tenantID, err
}
