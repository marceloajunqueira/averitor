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

// Erros de convite (códigos estáveis).
var (
	ErrInviteInvalid = errors.New("tenant.invite_invalid") // inexistente, usado, expirado ou revogado
	ErrNoSession     = errors.New("tenant.bootstrap_session_invalid")
)

// Invite é um convite emitido; Token só existe na criação (o banco guarda o hash).
type Invite struct {
	ID        string `json:"id"`
	TenantID  string `json:"tenantId"`
	Email     string `json:"email"`
	ExpiresAt string `json:"expiresAt"`
	UsedAt    string `json:"usedAt,omitempty"`
	RevokedAt string `json:"revokedAt,omitempty"`
	Token     string `json:"-"`
}

// BootstrapSession é a sessão do primeiro acesso: só alcança o cadastro do login do tenant.
type BootstrapSession struct {
	ID       string
	TenantID string
	Email    string
	InviteID string
}

// Invites emite e consome os convites de primeiro acesso dos tenants.
type Invites struct {
	DB  *db.DB
	Now func() time.Time
}

func (i *Invites) now() time.Time {
	if i.Now != nil {
		return i.Now()
	}
	return time.Now()
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Create emite um convite para o e-mail e revoga os pendentes dele no tenant (reenviar invalida o anterior).
func (i *Invites) Create(ctx context.Context, tenantID, email, actor string) (*Invite, error) {
	e, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := i.now().UTC()
	exp := now.Add(time.Duration(IntSetting(ctx, i.DB, SettingInviteHours)) * time.Hour)
	inv := &Invite{ID: db.NewID(), TenantID: tenantID, Email: e, ExpiresAt: exp.Format(time.RFC3339Nano), Token: token}
	tx, err := i.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := now.Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE tenant_invites SET revoked_at = ? WHERE tenant_id = ? AND email = ? AND used_at IS NULL AND revoked_at IS NULL`, stamp, tenantID, e); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tenant_bootstrap_sessions WHERE tenant_id = ? AND email = ?`, tenantID, e); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tenant_invites (id, tenant_id, email, token_hash, expires_at, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		inv.ID, tenantID, e, hashToken(token), inv.ExpiresAt, actor, stamp); err != nil {
		return nil, err
	}
	return inv, tx.Commit()
}

// List devolve os convites do tenant (sem o token), os mais recentes primeiro.
func (i *Invites) List(ctx context.Context, tenantID string) ([]Invite, error) {
	rows, err := i.DB.Read.QueryContext(ctx,
		`SELECT id, tenant_id, email, expires_at, COALESCE(used_at,''), COALESCE(revoked_at,'') FROM tenant_invites WHERE tenant_id = ? ORDER BY created_at DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var v Invite
		if err := rows.Scan(&v.ID, &v.TenantID, &v.Email, &v.ExpiresAt, &v.UsedAt, &v.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Revoke invalida o convite e as sessões de primeiro acesso nascidas dele.
func (i *Invites) Revoke(ctx context.Context, tenantID, inviteID string) error {
	res, err := i.DB.Write.ExecContext(ctx, `UPDATE tenant_invites SET revoked_at = ? WHERE id = ? AND tenant_id = ? AND revoked_at IS NULL`,
		i.now().UTC().Format(time.RFC3339Nano), inviteID, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrInviteInvalid
	}
	_, err = i.DB.Write.ExecContext(ctx, `DELETE FROM tenant_bootstrap_sessions WHERE invite_id = ?`, inviteID)
	return err
}

// Redeem consome o token no host do tenant: o convite vale uma vez, e a sessão de primeiro acesso dura até o convite expirar.
// O token de outro tenant não abre este.
func (i *Invites) Redeem(ctx context.Context, tenantID, token string) (*BootstrapSession, string, error) {
	var id, email, exp string
	var used, revoked sql.NullString
	err := i.DB.Read.QueryRowContext(ctx,
		`SELECT id, email, expires_at, used_at, revoked_at FROM tenant_invites WHERE token_hash = ? AND tenant_id = ?`,
		hashToken(token), tenantID).Scan(&id, &email, &exp, &used, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrInviteInvalid
	}
	if err != nil {
		return nil, "", err
	}
	t, perr := time.Parse(time.RFC3339Nano, exp)
	if perr != nil || !i.now().Before(t) || used.Valid || revoked.Valid {
		return nil, "", ErrInviteInvalid
	}
	now := i.now().UTC().Format(time.RFC3339Nano)
	res, err := i.DB.Write.ExecContext(ctx, `UPDATE tenant_invites SET used_at = ? WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`, now, id)
	if err != nil {
		return nil, "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, "", ErrInviteInvalid
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	cookie := base64.RawURLEncoding.EncodeToString(raw)
	if _, err := i.DB.Write.ExecContext(ctx,
		`INSERT INTO tenant_bootstrap_sessions (id, tenant_id, invite_id, email, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		hashToken(cookie), tenantID, id, email, exp, now); err != nil {
		return nil, "", err
	}
	return &BootstrapSession{ID: hashToken(cookie), TenantID: tenantID, Email: email, InviteID: id}, cookie, nil
}

// Lookup devolve a sessão de primeiro acesso do cookie, no tenant do host.
func (i *Invites) Lookup(ctx context.Context, tenantID, cookie string) (*BootstrapSession, error) {
	var s BootstrapSession
	var exp string
	err := i.DB.Read.QueryRowContext(ctx,
		`SELECT id, tenant_id, invite_id, email, expires_at FROM tenant_bootstrap_sessions WHERE id = ? AND tenant_id = ?`,
		hashToken(cookie), tenantID).Scan(&s.ID, &s.TenantID, &s.InviteID, &s.Email, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse(time.RFC3339Nano, exp); perr != nil || !i.now().Before(t) {
		return nil, ErrNoSession
	}
	return &s, nil
}

// EndTenant encerra todas as sessões de primeiro acesso do tenant (o login dele ficou ativo).
func (i *Invites) EndTenant(ctx context.Context, tenantID string) error {
	_, err := i.DB.Write.ExecContext(ctx, `DELETE FROM tenant_bootstrap_sessions WHERE tenant_id = ?`, tenantID)
	return err
}
