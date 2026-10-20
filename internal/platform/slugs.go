package platform

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Erros de slug (códigos estáveis do contrato: tenant.slug_*).
var (
	ErrSlugInvalid  = errors.New("tenant.slug_invalid")
	ErrSlugTaken    = errors.New("tenant.slug_taken")
	ErrSlugReserved = errors.New("tenant.slug_reserved")
)

var slugRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,38})[a-z0-9]$`)

var reservedSlugs = map[string]bool{
	"www": true, "admin": true, "api": true, "central": true, "app": true, "apps": true, "mail": true,
	"gateway": true, "averitor": true, "coolify": true, "gitea": true, "static": true, "assets": true,
}

// Slugs valida e reserva os slugs dos tenants (subdomínios).
type Slugs struct {
	DB *db.DB
	// CentralHost é o host da central; o primeiro rótulo dele também é reservado.
	CentralHost string
	Now         func() time.Time
}

func (s *Slugs) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// NormalizeSlug põe o slug em minúsculas e sem espaços nas pontas.
func NormalizeSlug(raw string) string { return strings.ToLower(strings.TrimSpace(raw)) }

// Check valida o formato e a disponibilidade do slug. selfTenant é o tenant que está trocando de slug ("" ao criar): o
// próprio slug dele (e a reserva dele) não conta como ocupado.
func (s *Slugs) Check(ctx context.Context, raw, selfTenant string) (string, error) {
	slug := NormalizeSlug(raw)
	if !slugRE.MatchString(slug) {
		return "", ErrSlugInvalid
	}
	if reservedSlugs[slug] || (s.CentralHost != "" && slug == strings.SplitN(NormalizeHost(s.CentralHost), ".", 2)[0]) {
		return "", ErrSlugReserved
	}
	var owner string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT id FROM tenants WHERE slug = ?`, slug).Scan(&owner)
	if err == nil && owner != selfTenant {
		return "", ErrSlugTaken
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var until, by string
	err = s.DB.Read.QueryRowContext(ctx, `SELECT tenant_id, reserved_until FROM slug_reservations WHERE slug = ?`, slug).Scan(&by, &until)
	if err == nil {
		if t, perr := time.Parse(time.RFC3339Nano, until); perr == nil && s.now().Before(t) && by != selfTenant {
			return "", ErrSlugTaken
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return slug, nil
}

// Reserve guarda o slug antigo de um tenant até `until`, para ninguém assumir o endereço de quem foi renomeado.
func (s *Slugs) Reserve(ctx context.Context, slug, tenantID string, until time.Time) error {
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT INTO slug_reservations (slug, tenant_id, reserved_until) VALUES (?, ?, ?)
		 ON CONFLICT(slug) DO UPDATE SET tenant_id = excluded.tenant_id, reserved_until = excluded.reserved_until`,
		slug, tenantID, until.UTC().Format(time.RFC3339Nano))
	return err
}
