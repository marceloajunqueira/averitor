// Package areas guarda as áreas (divisões da organização) e seus membros.
package areas

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"

	"github.com/craftero/craftero/internal/db"
)

var (
	ErrNotFound    = errors.New("área não encontrada")
	ErrSlugTaken   = errors.New("já existe uma área com esse nome")
	ErrInvalidName = errors.New("nome de área inválido")
)

// Area é uma divisão da organização (ex.: Financeiro).
type Area struct {
	ID        string
	OrgID     string
	Name      string
	Slug      string
	CreatedAt string
}

// Repo acessa as tabelas areas e area_members.
type Repo struct{ db *db.DB }

func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

const cols = `id, org_id, name, slug, created_at`

func scan(row interface{ Scan(...any) error }) (*Area, error) {
	var a Area
	if err := row.Scan(&a.ID, &a.OrgID, &a.Name, &a.Slug, &a.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &a, nil
}

var fold = map[rune]rune{
	'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a',
	'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e',
	'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i',
	'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o',
	'ú': 'u', 'ù': 'u', 'û': 'u', 'ü': 'u',
	'ç': 'c', 'ñ': 'n',
}

// Slugify transforma o nome em um identificador com letras minúsculas, números e hífens.
func Slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if f, ok := fold[r]; ok {
			r = f
		}
		if (r >= 'a' && r <= 'z') || unicode.IsDigit(r) && r < 128 {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// Create cria a área; o slug vem do nome e precisa ser único na organização.
func (r *Repo) Create(ctx context.Context, orgID, name string) (*Area, error) {
	name = strings.TrimSpace(name)
	slug := Slugify(name)
	if name == "" || slug == "" {
		return nil, ErrInvalidName
	}
	a := &Area{ID: db.NewID(), OrgID: orgID, Name: name, Slug: slug, CreatedAt: db.Now()}
	_, err := r.db.Write.ExecContext(ctx, `INSERT INTO areas (`+cols+`) VALUES (?, ?, ?, ?, ?)`, a.ID, a.OrgID, a.Name, a.Slug, a.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: areas.org_id, areas.slug") {
			return nil, ErrSlugTaken
		}
		return nil, err
	}
	return a, nil
}

func (r *Repo) Get(ctx context.Context, orgID, id string) (*Area, error) {
	return scan(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM areas WHERE org_id = ? AND id = ?`, orgID, id))
}

func (r *Repo) list(ctx context.Context, q string, args ...any) ([]Area, error) {
	rows, err := r.db.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Area
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (r *Repo) List(ctx context.Context, orgID string) ([]Area, error) {
	return r.list(ctx, `SELECT `+cols+` FROM areas WHERE org_id = ? ORDER BY name`, orgID)
}

// ListForUser devolve as áreas às quais o usuário pertence.
func (r *Repo) ListForUser(ctx context.Context, orgID, userID string) ([]Area, error) {
	return r.list(ctx, `SELECT a.id, a.org_id, a.name, a.slug, a.created_at
		FROM areas a JOIN area_members m ON m.area_id = a.id
		WHERE a.org_id = ? AND m.user_id = ? ORDER BY a.name`, orgID, userID)
}

func (r *Repo) AddMember(ctx context.Context, areaID, userID string) error {
	_, err := r.db.Write.ExecContext(ctx, `INSERT OR IGNORE INTO area_members (area_id, user_id, created_at) VALUES (?, ?, ?)`, areaID, userID, db.Now())
	return err
}

func (r *Repo) RemoveMember(ctx context.Context, areaID, userID string) error {
	_, err := r.db.Write.ExecContext(ctx, `DELETE FROM area_members WHERE area_id = ? AND user_id = ?`, areaID, userID)
	return err
}

// Members devolve os ids dos usuários da área.
func (r *Repo) Members(ctx context.Context, areaID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT user_id FROM area_members WHERE area_id = ? ORDER BY created_at`, areaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Repo) IsMember(ctx context.Context, areaID, userID string) (bool, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM area_members WHERE area_id = ? AND user_id = ?`, areaID, userID).Scan(&n)
	return n > 0, err
}

// IsAdmin diz se a pessoa é admin da área (membro com is_admin).
func (r *Repo) IsAdmin(ctx context.Context, areaID, userID string) (bool, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM area_members WHERE area_id = ? AND user_id = ? AND is_admin = 1`, areaID, userID).Scan(&n)
	return n > 0, err
}

// AdminAreaIDs devolve as áreas da organização em que a pessoa é admin de área.
func (r *Repo) AdminAreaIDs(ctx context.Context, orgID, userID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT a.id FROM areas a JOIN area_members m ON m.area_id = a.id
		WHERE a.org_id = ? AND m.user_id = ? AND m.is_admin = 1 ORDER BY a.name`, orgID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetMemberAdmin liga ou desliga o admin de área de um membro; quem não é membro dá ErrNotFound.
func (r *Repo) SetMemberAdmin(ctx context.Context, areaID, userID string, admin bool) error {
	v := 0
	if admin {
		v = 1
	}
	res, err := r.db.Write.ExecContext(ctx, `UPDATE area_members SET is_admin = ? WHERE area_id = ? AND user_id = ?`, v, areaID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountApps devolve quantos apps a área tem (a exclusão de área com apps é bloqueada, FR-028a).
func (r *Repo) CountApps(ctx context.Context, areaID string) (int, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM apps WHERE area_id = ?`, areaID).Scan(&n)
	return n, err
}

// Delete apaga a área sem verificar apps; quem chama deve checar CountApps antes.
func (r *Repo) Delete(ctx context.Context, orgID, id string) error {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM areas WHERE org_id = ? AND id = ?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
