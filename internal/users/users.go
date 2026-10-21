// Package users guarda os usuários (perfis admin e user) e as regras sobre o último admin.
package users

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/i18n"
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

var (
	ErrNotFound    = errors.New("usuário não encontrado")
	ErrLastAdmin   = errors.New("o último admin não pode ser rebaixado")
	ErrBadRole     = errors.New("perfil inválido")
	ErrBadLanguage = errors.New("idioma inválido")
	ErrBadEmail    = errors.New("e-mail inválido")
	ErrEmailTaken  = errors.New("já existe um usuário com esse e-mail")
)

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// User é uma pessoa autenticada por login único.
type User struct {
	ID          string
	OrgID       string
	Email       string
	Name        string
	Role        string
	CreatedAt   string
	LastLoginAt string
	// Language é o idioma preferido da pessoa (pt-BR ou en-US); vazio enquanto ela não escolheu um.
	Language string
	// Kind é "person" (padrão) ou "support": o usuário virtual da sessão de suporte da plataforma, que não aparece nas listas.
	Kind string
}

// Tipos de usuário.
const (
	KindPerson  = "person"
	KindSupport = "support"
)

// SupportEmail e SupportName identificam o usuário virtual do suporte da plataforma (o domínio .invalid nunca recebe login).
const (
	SupportEmail = "suporte@plataforma.averitor.invalid"
	SupportName  = "Suporte da plataforma"
)

// Store acessa a tabela users.
type Store struct{ db *db.DB }

func New(d *db.DB) *Store { return &Store{db: d} }

const cols = `id, org_id, email, name, role, created_at, COALESCE(last_login_at, ''), language, kind`

func scan(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	if err := row.Scan(&u.ID, &u.OrgID, &u.Email, &u.Name, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.Language, &u.Kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

// NormalizeEmail deixa o e-mail em minúsculas e sem espaços.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func (s *Store) GetByID(ctx context.Context, orgID, id string) (*User, error) {
	return scan(s.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM users WHERE org_id = ? AND id = ?`, orgID, id))
}

func (s *Store) GetByEmail(ctx context.Context, orgID, email string) (*User, error) {
	return scan(s.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM users WHERE org_id = ? AND email = ?`, orgID, NormalizeEmail(email)))
}

// List devolve todos os usuários da organização, os mais antigos primeiro.
func (s *Store) List(ctx context.Context, orgID string) ([]User, error) {
	rows, err := s.db.Read.QueryContext(ctx, `SELECT `+cols+` FROM users WHERE org_id = ? AND kind != 'support' ORDER BY created_at, email`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// Create insere um usuário; role deve ser admin ou user.
func (s *Store) Create(ctx context.Context, orgID, email, name, role string) (*User, error) {
	if role != RoleAdmin && role != RoleUser {
		return nil, ErrBadRole
	}
	id := db.NewID()
	now := db.Now()
	if _, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO users (id, org_id, email, name, role, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, orgID, NormalizeEmail(email), name, role, now); err != nil {
		return nil, err
	}
	return &User{ID: id, OrgID: orgID, Email: NormalizeEmail(email), Name: name, Role: role, CreatedAt: now}, nil
}

// Preregister cadastra uma pessoa antes do primeiro acesso (perfil user, sem último acesso). O login a reconhece pelo
// e-mail, então ela já pode ser colocada em áreas. O filtro de domínios do login continua valendo para ela.
func (s *Store) Preregister(ctx context.Context, orgID, email, name string) (*User, error) {
	email = NormalizeEmail(email)
	if len(email) > 254 || !emailRe.MatchString(email) {
		return nil, ErrBadEmail
	}
	if _, err := s.GetByEmail(ctx, orgID, email); err == nil {
		return nil, ErrEmailTaken
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	u, err := s.Create(ctx, orgID, email, strings.TrimSpace(name), RoleUser)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return nil, ErrEmailTaken
	}
	return u, err
}

// EnsureBootstrapAdmin garante o primeiro admin indicado na instalação (FR-015c).
func (s *Store) EnsureBootstrapAdmin(ctx context.Context, orgID, email string) (*User, error) {
	u, err := s.GetByEmail(ctx, orgID, email)
	if err == nil {
		if u.Role != RoleAdmin {
			if _, err := s.db.Write.ExecContext(ctx, `UPDATE users SET role = 'admin' WHERE id = ?`, u.ID); err != nil {
				return nil, err
			}
			u.Role = RoleAdmin
		}
		return u, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return s.Create(ctx, orgID, email, "", RoleAdmin)
}

// SetLanguage grava o idioma preferido da pessoa; só aceita os idiomas entregues.
func (s *Store) SetLanguage(ctx context.Context, orgID, userID, lang string) error {
	if !i18n.Valid(lang) {
		return ErrBadLanguage
	}
	res, err := s.db.Write.ExecContext(ctx, `UPDATE users SET language = ? WHERE org_id = ? AND id = ?`, lang, orgID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetRole promove ou rebaixa um usuário; o último admin não pode ser rebaixado.
func (s *Store) SetRole(ctx context.Context, orgID, userID, role string) error {
	if role != RoleAdmin && role != RoleUser {
		return ErrBadRole
	}
	tx, err := s.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var current string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE org_id = ? AND id = ?`, orgID, userID).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if current == RoleAdmin && role != RoleAdmin {
		var admins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE org_id = ? AND role = 'admin' AND kind != 'support'`, orgID).Scan(&admins); err != nil {
			return err
		}
		if admins <= 1 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE org_id = ? AND id = ?`, role, orgID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// EnsureSupport devolve o usuário virtual do suporte da plataforma, criando-o na primeira vez. Ele é admin, não aparece nas
// listas de pessoas, não conta como admin do tenant e não tem login próprio: só entra por uma sessão de suporte.
func (s *Store) EnsureSupport(ctx context.Context, orgID string) (*User, error) {
	if u, err := s.GetByEmail(ctx, orgID, SupportEmail); err == nil {
		return u, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if _, err := s.db.Write.ExecContext(ctx,
		`INSERT OR IGNORE INTO users (id, org_id, email, name, role, kind, created_at) VALUES (?, ?, ?, ?, 'admin', 'support', ?)`,
		db.NewID(), orgID, SupportEmail, SupportName, db.Now()); err != nil {
		return nil, err
	}
	return s.GetByEmail(ctx, orgID, SupportEmail)
}
