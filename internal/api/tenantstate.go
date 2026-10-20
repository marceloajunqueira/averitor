package api

import (
	"net/http"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
)

// CodeTenantSuspended é o erro de toda rota de um tenant que não está ativo.
const CodeTenantSuspended = "tenant.suspended"

// suspendedGuard barra o tenant suspenso (ou em remoção): toda rota de API, de login, de ambiente e de webhook responde 403,
// exceto GET /api/v1/me, que a tela usa para mostrar "Ambiente suspenso". Os arquivos da SPA continuam saindo para quem tem
// sessão; quem não tem recebe a página neutra, sem pistas de que o tenant existe. Sem TenantState (standalone) não faz nada.
func suspendedGuard(d Deps) func(http.Handler) http.Handler {
	if d.TenantState == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := orgctx.ID(r.Context())
			if !ok || d.TenantState(r.Context(), id) == "active" {
				next.ServeHTTP(w, r)
				return
			}
			p := r.URL.Path
			if p == "/healthz" || (r.Method == http.MethodGet && p == "/api/v1/me") {
				next.ServeHTTP(w, r)
				return
			}
			if isBackendPath(p) {
				apierr.Write(w, apierr.New(http.StatusForbidden, CodeTenantSuspended, nil))
				return
			}
			if _, err := r.Cookie(auth.CookieName); err != nil {
				NeutralPage(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isBackendPath(p string) bool {
	for _, prefix := range []string{"/api/", "/auth/", "/hooks/", "/internal/", "/w/", "/t/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}
