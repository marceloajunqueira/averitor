// Package orgctx carrega a organização da requisição. A v1 tem uma única organização,
// mas todo acesso a dados passa por um org_id (FR-032).
package orgctx

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/db"
)

type ctxKey struct{}

// With devolve um contexto que carrega orgID e roteia o banco de tenant para ele.
func With(ctx context.Context, orgID string) context.Context {
	return db.WithTenant(context.WithValue(ctx, ctxKey{}, orgID), orgID)
}

// ID devolve a organização do contexto.
func ID(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(ctxKey{}).(string)
	return v, ok && v != ""
}

// Must devolve a organização do contexto ou falha; use em código que nunca deve rodar sem organização.
func Must(ctx context.Context) (string, error) {
	if id, ok := ID(ctx); ok {
		return id, nil
	}
	return "", errors.New("orgctx: requisição sem organização")
}

// Resolver decide a organização de uma requisição (por domínio, cabeçalho etc. em versões multi-tenant).
type Resolver interface {
	Resolve(r *http.Request) (string, error)
}

// Single é o resolvedor da v1: toda requisição pertence à mesma organização.
type Single struct{ OrgID string }

func (s Single) Resolve(*http.Request) (string, error) { return s.OrgID, nil }

// EnsureDefault garante que existe uma organização e devolve o resolvedor de organização única.
func EnsureDefault(ctx context.Context, d *db.DB, name string) (Single, error) {
	var id string
	err := d.Read.QueryRowContext(ctx, `SELECT id FROM orgs ORDER BY created_at LIMIT 1`).Scan(&id)
	if err == nil {
		return Single{OrgID: id}, nil
	}
	id = db.NewID()
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO orgs (id, name, created_at) VALUES (?, ?, ?)`, id, name, db.Now()); err != nil {
		return Single{}, err
	}
	return Single{OrgID: id}, nil
}

// EnsureWithID garante que a organização id existe no banco do tenant (instalação nova: o id da organização é o id do tenant).
func EnsureWithID(ctx context.Context, d *db.DB, id, name string) error {
	_, err := d.Write.ExecContext(ctx, `INSERT OR IGNORE INTO orgs (id, name, created_at) VALUES (?, ?, ?)`, id, name, db.Now())
	return err
}

// Middleware coloca a organização resolvida no contexto de cada requisição.
func Middleware(res Resolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := res.Resolve(r)
			if err != nil {
				http.Error(w, "organização não encontrada", http.StatusNotFound)
				return
			}
			next.ServeHTTP(w, r.WithContext(With(r.Context(), id)))
		})
	}
}
