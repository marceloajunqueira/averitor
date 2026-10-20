package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Erros dos super admins (códigos estáveis no contrato da API: superadmin.*).
var (
	ErrInvalidEmail      = errors.New("superadmin.invalid_email")
	ErrSuperAdminExists  = errors.New("superadmin.exists")
	ErrSuperAdminFixed   = errors.New("superadmin.fixed")
	ErrLastSuperAdmin    = errors.New("superadmin.last")
	ErrSuperAdminMissing = errors.New("superadmin.not_found")
)

// Origens de um super admin.
const (
	SourceEnv        = "env"
	SourceRegistered = "registered"
)

// SuperAdmin é uma pessoa que opera a plataforma.
type SuperAdmin struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Source      string `json:"source"`
	CreatedBy   string `json:"createdBy,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// SuperAdmins gerencia os super admins: os fixos (da configuração da instalação, reaplicados a cada subida e não removíveis
// pela central) e os cadastrados por outros super admins (FR-002, FR-002b).
type SuperAdmins struct {
	DB    *db.DB
	Audit *Audit
}

// NormalizeEmail valida e põe o e-mail em minúsculas.
func NormalizeEmail(raw string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || !strings.Contains(e, "@") {
		return "", ErrInvalidEmail
	}
	return e, nil
}

// SyncFixed reaplica a lista de e-mails fixos: cria os que faltam, promove a fixo quem já era cadastrado com o mesmo e-mail e
// remove os fixos que saíram da lista (a única forma de remover um fixo é tirá-lo da configuração).
func (s *SuperAdmins) SyncFixed(ctx context.Context, emails []string) error {
	want := map[string]bool{}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.Now()
	for _, raw := range emails {
		e, err := NormalizeEmail(raw)
		if err != nil {
			return err
		}
		want[e] = true
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO super_admins (email, display_name, source, created_by, created_at) VALUES (?, '', 'env', 'configuração', ?)
			 ON CONFLICT(email) DO UPDATE SET source = 'env', disabled_at = NULL`, e, now); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT email FROM super_admins WHERE source = 'env'`)
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			rows.Close()
			return err
		}
		if !want[e] {
			stale = append(stale, e)
		}
	}
	rows.Close()
	for _, e := range stale {
		if _, err := tx.ExecContext(ctx, `DELETE FROM super_admins WHERE email = ?`, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// List devolve os super admins ativos.
func (s *SuperAdmins) List(ctx context.Context) ([]SuperAdmin, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT email, display_name, source, created_by, created_at FROM super_admins WHERE disabled_at IS NULL ORDER BY source, email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SuperAdmin{}
	for rows.Next() {
		var a SuperAdmin
		if err := rows.Scan(&a.Email, &a.DisplayName, &a.Source, &a.CreatedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Get devolve o super admin ativo com o e-mail; ErrSuperAdminMissing se não existe.
func (s *SuperAdmins) Get(ctx context.Context, email string) (*SuperAdmin, error) {
	var a SuperAdmin
	err := s.DB.Read.QueryRowContext(ctx,
		`SELECT email, display_name, source, created_by, created_at FROM super_admins WHERE email = ? AND disabled_at IS NULL`,
		strings.ToLower(strings.TrimSpace(email))).Scan(&a.Email, &a.DisplayName, &a.Source, &a.CreatedBy, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSuperAdminMissing
	}
	return &a, err
}

// IsSuperAdmin diz se o e-mail é de um super admin ativo.
func (s *SuperAdmins) IsSuperAdmin(ctx context.Context, email string) bool {
	_, err := s.Get(ctx, email)
	return err == nil
}

// Add cadastra um super admin (origem "registered"). actor é o e-mail de quem cadastra.
func (s *SuperAdmins) Add(ctx context.Context, actor, email, displayName string) (*SuperAdmin, error) {
	e, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, e); err == nil {
		return nil, ErrSuperAdminExists
	}
	now := db.Now()
	if _, err := s.DB.Write.ExecContext(ctx,
		`INSERT OR REPLACE INTO super_admins (email, display_name, source, created_by, created_at) VALUES (?, ?, 'registered', ?, ?)`,
		e, strings.TrimSpace(displayName), actor, now); err != nil {
		return nil, err
	}
	s.audit(ctx, actor, "superadmin.add", e, "")
	return &SuperAdmin{Email: e, DisplayName: strings.TrimSpace(displayName), Source: SourceRegistered, CreatedBy: actor, CreatedAt: now}, nil
}

// Remove tira um super admin cadastrado. Um fixo (da configuração) não sai pela central, e o último nunca sai.
func (s *SuperAdmins) Remove(ctx context.Context, actor, email string) error {
	a, err := s.Get(ctx, email)
	if err != nil {
		return err
	}
	if a.Source == SourceEnv {
		return ErrSuperAdminFixed
	}
	var n int
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM super_admins WHERE disabled_at IS NULL`).Scan(&n); err != nil {
		return err
	}
	if n <= 1 {
		return ErrLastSuperAdmin
	}
	if _, err := s.DB.Write.ExecContext(ctx, `DELETE FROM super_admins WHERE email = ?`, a.Email); err != nil {
		return err
	}
	s.audit(ctx, actor, "superadmin.remove", a.Email, "")
	return nil
}

func (s *SuperAdmins) audit(ctx context.Context, actor, action, target, reason string) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, AuditEvent{Actor: actor, Action: action, TargetType: "super_admin", TargetID: target, Reason: reason,
			Details: map[string]any{"at": time.Now().UTC().Format(time.RFC3339)}})
	}
}
