package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/users"
)

const bootstrapCookie = "averitor_bootstrap"

// CodeBootstrapScope é o erro de uma sessão de primeiro acesso que tenta alcançar o que não é o cadastro do login.
const CodeBootstrapScope = "tenant.bootstrap_scope"

// bootstrapAllowed diz o que a sessão de primeiro acesso alcança: só o necessário para cadastrar e ativar o login do tenant.
func bootstrapAllowed(method, path string) bool {
	switch {
	case method == http.MethodGet && path == "/api/v1/me":
		return true
	case path == "/api/v1/connections" || strings.HasPrefix(path, "/api/v1/connections/"):
		return true
	// o cadastro do GitHub App (o login do tenant que usa GitHub): o admin vai ao GitHub e volta pelo callback
	case method == http.MethodGet && (path == "/api/v1/github-app/register" || path == "/api/v1/github-app/callback" || path == "/api/v1/github-app/authorized"):
		return true
	case path == "/api/v1/settings" && (method == http.MethodGet || method == http.MethodPut):
		return true
	}
	return false
}

// invite abre o primeiro acesso: o token do convite vira uma sessão restrita (cookie do host), e o convite não vale de novo.
func (h *handlers) invite(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	_, cookie, err := h.Bootstrap.Redeem(r.Context(), orgID, r.URL.Query().Get("token"))
	if err != nil {
		if errors.Is(err, platform.ErrInviteInvalid) {
			http.Redirect(w, r, h.BasePath+"/?login_error="+platform.ErrInviteInvalid.Error(), http.StatusFound)
			return
		}
		apierr.Write(w, err)
		return
	}
	h.setCookie(w, bootstrapCookie, cookie, time.Now().Add(time.Duration(platform.IntSetting(r.Context(), h.Bootstrap.DB, platform.SettingInviteHours))*time.Hour))
	http.Redirect(w, r, h.BasePath+"/", http.StatusFound)
}

// bootstrapAuth autentica a sessão de primeiro acesso como o admin convidado, só para as rotas permitidas. Deixa de valer
// quando o login do tenant fica ativo.
func (h *handlers) bootstrapAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.FromContext(r.Context()); ok {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(bootstrapCookie)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		orgID, ok := orgctx.ID(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		sess, err := h.Bootstrap.Lookup(r.Context(), orgID, c.Value)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if opts, err := h.Logins.Options(r.Context(), orgID); err == nil && len(opts) > 0 {
			_ = h.Bootstrap.EndTenant(r.Context(), orgID)
			next.ServeHTTP(w, r)
			return
		}
		u, err := h.Users.GetByEmail(r.Context(), orgID, sess.Email)
		if err != nil || u.Role != users.RoleAdmin {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") || !bootstrapAllowed(r.Method, r.URL.Path) {
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/w/") || strings.HasPrefix(r.URL.Path, "/t/") {
				apierr.Write(w, apierr.New(http.StatusForbidden, CodeBootstrapScope, nil))
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}
