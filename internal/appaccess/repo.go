// Package appaccess decide quem acessa cada app publicado: visibilidade (protegido ou público), concessões por e-mail, a
// avaliação de acesso no login (admin, membro da área ou concessão) e o snapshot consumido pelo gateway.
package appaccess

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Erros de validação das concessões e da visibilidade.
var (
	ErrEmailInvalid       = errors.New("e-mail inválido")
	ErrDomainNotAllowed   = errors.New("domínio de e-mail não autorizado")
	ErrPublicNeedsConfirm = errors.New("tornar o app público exige confirmação")
	ErrBadVisibility      = errors.New("visibilidade inválida")
	ErrLoginNotConfigured = errors.New("o login dos apps não está configurado")
	ErrGrantNotFound      = errors.New("concessão não encontrada")
	ErrExternalMode       = errors.New("o acesso aos apps é controlado fora do Averitor")
	ErrBadMode            = errors.New("modo de acesso inválido")
	ErrPublicAdminOnly    = errors.New("só o administrador pode tornar o app público")
	ErrDomainAdminOnly    = errors.New("só o administrador pode abrir o app para o domínio")
	ErrNoDomains          = errors.New("o login dos apps não tem domínios de e-mail definidos")
	ErrAreaInvalid        = errors.New("área inexistente")
	ErrAreaNotAllowed     = errors.New("só dá para escolher ou tirar áreas das quais você faz parte")
	ErrNoAreas            = errors.New("escolha ao menos uma área")
	ErrTooManyEmails      = errors.New("e-mails demais")
	emailRe               = regexp.MustCompile(`^[a-z0-9._%+\-]+@[a-z0-9\-]+(\.[a-z0-9\-]+)+$`)
)

// NormalizeEmail passa o e-mail para minúsculas e confere o formato.
func NormalizeEmail(s string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(s))
	if len(e) > 254 || !emailRe.MatchString(e) {
		return "", ErrEmailInvalid
	}
	return e, nil
}

// Grant é a concessão de acesso a um app para um e-mail.
type Grant struct {
	Email     string `json:"email"`
	GrantedBy string `json:"grantedBy,omitempty"` // e-mail de quem concedeu
	CreatedAt string `json:"createdAt"`
}

// Repo acessa app_access_grants.
type Repo struct{ db *db.DB }

// NewRepo cria o repositório.
func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

// List devolve as concessões do app, da mais antiga para a mais nova.
func (r *Repo) List(ctx context.Context, appID string) ([]Grant, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT g.email, COALESCE(u.email, ''), g.created_at FROM app_access_grants g
		LEFT JOIN users u ON u.id = g.granted_by WHERE g.app_id = ? ORDER BY g.created_at, g.email`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.Email, &g.GrantedBy, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Has diz se o e-mail (já em minúsculas) tem concessão no app.
func (r *Repo) Has(ctx context.Context, appID, email string) (bool, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_access_grants WHERE app_id = ? AND email = ?`, appID, email).Scan(&n)
	return n > 0, err
}

// Add grava a concessão (repetir não muda nada); devolve se era nova.
func (r *Repo) Add(ctx context.Context, orgID, appID, email, by string) (bool, error) {
	var granted any
	if by != "" {
		granted = by
	}
	res, err := r.db.Write.ExecContext(ctx, `INSERT OR IGNORE INTO app_access_grants (org_id, app_id, email, granted_by, created_at) VALUES (?,?,?,?,?)`,
		orgID, appID, email, granted, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Remove apaga a concessão; devolve se existia.
func (r *Repo) Remove(ctx context.Context, appID, email string) (bool, error) {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM app_access_grants WHERE app_id = ? AND email = ?`, appID, email)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ByOrg devolve os e-mails concedidos de todos os apps da organização, por app.
func (r *Repo) ByOrg(ctx context.Context, orgID string) (map[string][]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT app_id, email FROM app_access_grants WHERE org_id = ?`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var app, email string
		if err := rows.Scan(&app, &email); err != nil {
			return nil, err
		}
		out[app] = append(out[app], email)
	}
	return out, rows.Err()
}

// AreasByOrg devolve as áreas escolhidas de cada app da organização (app sem escolha vale a área dele).
func (r *Repo) AreasByOrg(ctx context.Context, orgID string) (map[string][]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT aa.app_id, aa.area_id FROM app_access_areas aa JOIN apps a ON a.id = aa.app_id WHERE a.org_id = ? ORDER BY aa.area_id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var app, area string
		if err := rows.Scan(&app, &area); err != nil {
			return nil, err
		}
		out[app] = append(out[app], area)
	}
	return out, rows.Err()
}

// Saved é a política gravada de um app.
type Saved struct {
	Visibility string
	Mode       string
	AreaIDs    []string
	Emails     []string
}

// Save grava a política inteira de uma vez: visibilidade, modo, áreas escolhidas e e-mails liberados (só mexe nas linhas
// que mudaram, para manter quem concedeu e quando). Devolve os e-mails acrescentados e retirados.
func (r *Repo) Save(ctx context.Context, orgID, appID, by string, in Saved) (added, removed []string, err error) {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	mode, domain := in.Mode, 0
	if mode == ModeDomain {
		mode, domain = ModeAreas, 1 // o CHECK de access_mode não aceita 'domain'
	}
	if _, err := tx.ExecContext(ctx, `UPDATE apps SET visibility = ?, access_mode = ?, access_domain = ? WHERE id = ? AND org_id = ?`, in.Visibility, mode, domain, appID, orgID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM app_access_areas WHERE app_id = ?`, appID); err != nil {
		return nil, nil, err
	}
	for _, id := range in.AreaIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_access_areas (app_id, area_id) VALUES (?, ?)`, appID, id); err != nil {
			return nil, nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT email FROM app_access_grants WHERE app_id = ?`, appID)
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			rows.Close()
			return nil, nil, err
		}
		have[e] = true
	}
	rows.Close()
	want := map[string]bool{}
	var granted any
	if by != "" {
		granted = by
	}
	for _, e := range in.Emails {
		want[e] = true
		if !have[e] {
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_access_grants (org_id, app_id, email, granted_by, created_at) VALUES (?,?,?,?,?)`,
				orgID, appID, e, granted, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
				return nil, nil, err
			}
			added = append(added, e)
		}
	}
	for e := range have {
		if !want[e] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM app_access_grants WHERE app_id = ? AND email = ?`, appID, e); err != nil {
				return nil, nil, err
			}
			removed = append(removed, e)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed, tx.Commit()
}
