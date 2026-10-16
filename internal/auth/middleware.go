package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

// CookieName é o nome do cookie de sessão.
const CookieName = "averitor_session"

type userKey struct{}

// FromContext devolve o usuário autenticado da requisição.
func FromContext(ctx context.Context) (*users.User, bool) {
	u, ok := ctx.Value(userKey{}).(*users.User)
	return u, ok
}

// WithUser é usado nos testes e nos fluxos que autenticam sem cookie.
func WithUser(ctx context.Context, u *users.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// Authenticator lê o cookie, carrega o usuário e o coloca no contexto.
type Authenticator struct {
	Sessions *Sessions
	Users    *users.Store
}

// Middleware identifica o usuário quando há sessão válida; não bloqueia requisições anônimas.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(CookieName); err == nil {
			if userID, err := a.Sessions.Lookup(r.Context(), c.Value); err == nil {
				if orgID, ok := orgctx.ID(r.Context()); ok {
					u, err := a.Users.GetByID(r.Context(), orgID, userID)
					switch {
					case err == nil:
						r = r.WithContext(WithUser(r.Context(), u))
					case !errors.Is(err, users.ErrNotFound):
						apierr.Write(w, err)
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAuth responde 401 quando não há usuário autenticado.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			apierr.Write(w, apierr.Unauthorized())
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireRole exige autenticação e o perfil indicado (admin também vale onde se pede user).
func RequireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, ok := FromContext(r.Context())
			if !ok {
				apierr.Write(w, apierr.Unauthorized())
				return
			}
			if role == users.RoleAdmin && u.Role != users.RoleAdmin {
				apierr.Write(w, apierr.Forbidden())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
