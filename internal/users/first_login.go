package users

import (
	"context"
	"errors"

	"github.com/averitor/averitor/internal/db"
)

// UpsertLogin cria o usuário no primeiro login (perfil user, sem áreas) ou atualiza o último acesso.
// O e-mail indicado na instalação entra como admin (FR-014a, FR-015c).
func (s *Store) UpsertLogin(ctx context.Context, orgID, email, name, bootstrapEmail string) (*User, error) {
	email = NormalizeEmail(email)
	u, err := s.GetByEmail(ctx, orgID, email)
	if errors.Is(err, ErrNotFound) {
		role := RoleUser
		if email == NormalizeEmail(bootstrapEmail) {
			role = RoleAdmin
		}
		u, err = s.Create(ctx, orgID, email, name, role)
	}
	if err != nil {
		return nil, err
	}
	now := db.Now()
	if name == "" {
		name = u.Name
	}
	if _, err := s.db.Write.ExecContext(ctx, `UPDATE users SET last_login_at = ?, name = ? WHERE id = ?`, now, name, u.ID); err != nil {
		return nil, err
	}
	u.LastLoginAt, u.Name = now, name
	return u, nil
}
