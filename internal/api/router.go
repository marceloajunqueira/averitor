// Package api monta o roteador HTTP do Averitor: healthz, login, API REST /api/v1 e o SPA embutido.
package api

import (
	"context"
	"html"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
)

// Deps reúne o que os handlers precisam; cada fatia de funcionalidade acrescenta suas rotas via Mount.
type Deps struct {
	Log           *slog.Logger
	PublicURL     string
	BasePath      string // prefixo sob o qual o navegador acessa o Averitor (vazio na raiz)
	BootstrapMail string
	Org           orgctx.Resolver
	Logins        auth.Logins // provedores de login e domínios de e-mail autorizados em cada um
	// GitTokens guarda o token OAuth de quem entra (opcional; só recebe token quando o login tem gitAccess ligado).
	GitTokens interface {
		Save(ctx context.Context, orgID, userID, connectionID string, tok *oauth2.Token) error
	}
	// SetupToken habilita o primeiro acesso (POST /auth/setup) enquanto não há provedor de login ativo; vazio desliga.
	SetupToken string
	Sessions   *auth.Sessions
	Users      *users.Store
	Areas      *areas.Repo       // alimenta a lista de áreas do /me e os guardas de admin de área
	Apps       *apps.Repo        // opcional: os guardas de admin de área conferem a área do app
	Settings   *settings.Service // opcional: alimenta o idioma do /me
	Web        fs.FS
	Proxy      http.Handler // proxy do editor em /w/ (opcional)
	Terminal   http.Handler // terminal por WebSocket em /t/ (opcional)
	// Public registra rotas sem sessão (webhooks recebidos).
	Public     []func(mux *http.ServeMux)
	SessionTTL time.Duration
	// Mode é o modo da instalação: "standalone" (padrão) ou "multi-tenant". No standalone o admin acumula o perfil de
	// plataforma e vê as funções de operação em /api/v1/platform/*.
	Mode string
	// Bootstrap habilita o primeiro acesso por convite (multi-tenant): GET /auth/invite e a sessão restrita ao cadastro do login.
	Bootstrap *platform.Invites
	// Support habilita a entrada do suporte da plataforma (GET /auth/support com o ticket da central); só no multi-tenant.
	Support SupportAccess
	// Audit registra a entrada do suporte na auditoria do tenant (opcional).
	Audit *audit.Recorder
	// TenantState devolve o estado do tenant (active, suspended...); sem ele vale "active".
	TenantState func(ctx context.Context, tenantID string) string

	// Mounts registram rotas adicionais em /api/v1 (a organização já está no contexto).
	Mounts []func(mux *http.ServeMux, g Guards)
}

// Guards são os middlewares de acesso que as rotas montadas usam.
type Guards struct {
	Auth  func(http.Handler) http.Handler // qualquer pessoa logada
	Admin func(http.Handler) http.Handler // só admin
	// Manager deixa passar o admin e o admin de área; o handler filtra pelas áreas dele (managedAreaIDs, canManageArea).
	Manager func(http.Handler) http.Handler
	// AppManager é o Manager das rotas {id} de um app: o admin de área só passa se o app for de uma área dele.
	AppManager func(http.Handler) http.Handler
	// Platform deixa passar quem opera a plataforma: no standalone, o admin do tenant único; no multi-tenant, ninguém
	// nas rotas do tenant (a central é outro host e outra sessão).
	Platform func(http.Handler) http.Handler
}

// mode devolve o modo da instalação, com "standalone" como padrão.
func (d Deps) mode() string {
	if d.Mode == "" {
		return "standalone"
	}
	return d.Mode
}

// requirePlatform é o guarda das rotas /api/v1/platform/*.
func requirePlatform(mode string) func(http.Handler) http.Handler {
	if mode != "standalone" {
		return func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { apierr.Write(w, apierr.Forbidden()) })
		}
	}
	return auth.RequireRole(users.RoleAdmin)
}

// Router é o http.Handler completo do Averitor.
func Router(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	h := &handlers{Deps: d, secure: strings.HasPrefix(strings.ToLower(d.PublicURL), "https://")}
	authn := &auth.Authenticator{Sessions: d.Sessions, Users: d.Users}
	if d.Support != nil {
		authn.Support = d.Support
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /auth/providers", h.providers)
	mux.HandleFunc("POST /auth/setup", h.setup)
	mux.HandleFunc("GET /auth/setup", h.setupStatus)
	mux.HandleFunc("GET /auth/login", h.login)
	mux.HandleFunc("GET /auth/callback", h.callback)
	mux.HandleFunc("POST /auth/logout", h.logout)
	if d.Bootstrap != nil {
		mux.HandleFunc("GET /auth/invite", h.invite)
	}
	if d.Support != nil {
		mux.HandleFunc("GET /auth/support", h.supportEntry)
	}

	api := http.NewServeMux()
	api.Handle("GET /api/v1/me", auth.RequireAuth(http.HandlerFunc(h.me)))
	api.Handle("PUT /api/v1/me/language", auth.RequireAuth(http.HandlerFunc(h.setLanguage)))
	api.Handle("GET /api/v1/platform/info", auth.RequireAuth(requirePlatform(d.mode())(http.HandlerFunc(h.platformInfo))))
	for _, m := range d.Mounts {
		ag := &areaGuard{Areas: d.Areas, Apps: d.Apps}
		m(api, Guards{Auth: auth.RequireAuth, Admin: auth.RequireRole(users.RoleAdmin), Manager: ag.manager, AppManager: ag.appManager,
			Platform: func(next http.Handler) http.Handler { return auth.RequireAuth(requirePlatform(d.mode())(next)) }})
	}
	api.HandleFunc("/api/v1/", func(w http.ResponseWriter, _ *http.Request) { apierr.Write(w, apierr.NotFound()) })
	mux.Handle("/api/v1/", api)

	for _, m := range d.Public {
		m(mux)
	}
	if d.Terminal != nil {
		mux.Handle("/t/", d.Terminal)
	}
	if d.Proxy != nil {
		mux.Handle("/w/", d.Proxy)
	}
	mux.Handle("/", spa(d.Web, d.BasePath))

	var inner http.Handler = mux
	if d.Bootstrap != nil {
		inner = h.bootstrapAuth(mux)
	}
	return harden(h.secure, d.Log, orgctx.Middleware(d.Org)(suspendedGuard(d)(authn.Middleware(inner))))
}

// spa serve os arquivos do frontend e cai em index.html para rotas do cliente.
func spa(webFS fs.FS, base string) http.Handler {
	if webFS == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "frontend indisponível", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServerFS(webFS)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(webFS, p); err == nil && !st.IsDir() && !(base != "" && p == "index.html") {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(webFS, "index.html"); err != nil {
			http.Error(w, "frontend não construído", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if base != "" {
			serveIndexWithBase(w, webFS, base)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	})
}

// serveIndexWithBase entrega o index.html com o prefixo público nos endereços absolutos e na meta averitor-base (a CSP não permite script embutido).
func serveIndexWithBase(w http.ResponseWriter, webFS fs.FS, base string) {
	raw, err := fs.ReadFile(webFS, "index.html")
	if err != nil {
		http.Error(w, "frontend não construído", http.StatusServiceUnavailable)
		return
	}
	page := strings.NewReplacer(`src="/`, `src="`+base+`/`, `href="/`, `href="`+base+`/`).Replace(string(raw))
	page = strings.Replace(page, "<head>", `<head><meta name="averitor-base" content="`+html.EscapeString(base)+`">`, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}
