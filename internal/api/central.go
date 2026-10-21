package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/platform"
)

const (
	centralStateCookie = "averitor_central_state"
	centralNonceCookie = "averitor_central_nonce"
)

// CentralDeps monta o roteador do host da central (spec 004). Só existe no modo multi-tenant: o roteador do tenant não
// conhece nenhuma destas rotas, e a sessão da central é outra (cookie próprio, preso ao host).
type CentralDeps struct {
	Log       *slog.Logger
	PublicURL string
	Login     *platform.CentralLogin
	Admins    *platform.SuperAdmins
	Audit     *platform.Audit
	// SetupToken e SetupEmail habilitam o primeiro acesso (POST /central/auth/setup) enquanto não há provedor ativo.
	SetupToken string
	SetupEmail string
	Web        fs.FS
	// Mounts registram rotas em /api/v1/central/* (tenants, planos, auditoria...); passam pelo guarda CentralAuth.
	Mounts []func(mux *http.ServeMux, auth func(http.Handler) http.Handler)
	// Public registra rotas do host da central que não usam a sessão da central (as do gateway, por token).
	Public []func(mux *http.ServeMux)
}

type centralKey struct{}

// CentralAdmin devolve o super admin autenticado da requisição.
func CentralAdmin(ctx context.Context) (*platform.SuperAdmin, bool) {
	a, ok := ctx.Value(centralKey{}).(*platform.SuperAdmin)
	return a, ok
}

type central struct {
	CentralDeps
	secure     bool
	setupLimit setupLimiter
}

// CentralRouter é o http.Handler do host da central.
func CentralRouter(d CentralDeps) http.Handler {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	c := &central{CentralDeps: d, secure: strings.HasPrefix(strings.ToLower(d.PublicURL), "https://")}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /central/auth/login", c.login)
	mux.HandleFunc("GET /central/auth/callback", c.callback)
	mux.HandleFunc("POST /central/auth/logout", c.logout)
	mux.HandleFunc("GET /central/auth/setup", c.setupStatus)
	mux.HandleFunc("POST /central/auth/setup", c.setup)

	api := http.NewServeMux()
	api.Handle("GET /api/v1/central/me", c.requireAdmin(http.HandlerFunc(c.me)))
	api.Handle("GET /api/v1/central/login/config", c.requireAdmin(http.HandlerFunc(c.getLoginConfig)))
	api.Handle("PUT /api/v1/central/login/config", c.requireAdmin(http.HandlerFunc(c.putLoginConfig)))
	api.Handle("POST /api/v1/central/login/test", c.requireAdmin(http.HandlerFunc(c.testLogin)))
	api.Handle("GET /api/v1/central/super-admins", c.requireAdmin(http.HandlerFunc(c.listSuperAdmins)))
	api.Handle("POST /api/v1/central/super-admins", c.requireAdmin(http.HandlerFunc(c.addSuperAdmin)))
	api.Handle("DELETE /api/v1/central/super-admins/{email}", c.requireAdmin(http.HandlerFunc(c.removeSuperAdmin)))
	for _, m := range d.Mounts {
		m(api, c.requireAdmin)
	}
	api.HandleFunc("/api/v1/", func(w http.ResponseWriter, _ *http.Request) { apierr.Write(w, apierr.NotFound()) })
	mux.Handle("/api/v1/", api)
	for _, m := range d.Public {
		m(mux)
	}
	mux.Handle("/", centralSPA(d.Web))
	return harden(c.secure, d.Log, mux)
}

func (c *central) setCookie(w http.ResponseWriter, name, value string, expires time.Time) {
	// sem Domain: o cookie vale só neste host (FR-015)
	ck := &http.Cookie{Name: name, Value: value, Path: "/", Expires: expires, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode}
	if value == "" {
		ck.MaxAge = -1
	}
	http.SetCookie(w, ck)
}

func (c *central) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(platform.CentralCookieName)
		if err != nil {
			apierr.Write(w, apierr.Unauthorized())
			return
		}
		a, err := c.Login.Lookup(r.Context(), ck.Value)
		if err != nil {
			apierr.Write(w, apierr.Unauthorized())
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), centralKey{}, a)))
	})
}

func (c *central) record(r *http.Request, actor, action, target string, details map[string]any) {
	if c.Audit == nil {
		return
	}
	if err := c.Audit.Record(r.Context(), platform.AuditEvent{Actor: actor, Action: action, TargetType: "central", TargetID: target, Details: details}); err != nil {
		c.Log.Warn("não foi possível registrar a auditoria da central", "action", action, "err", err)
	}
}

func (c *central) login(w http.ResponseWriter, r *http.Request) {
	idp, err := c.Login.Provider(r.Context())
	if errors.Is(err, platform.ErrNoCentralLogin) {
		http.Redirect(w, r, "/?login_error="+apierr.CodeNotFound, http.StatusFound)
		return
	}
	if err != nil {
		c.Log.Warn("provedor de login da central indisponível", "err", err)
		http.Redirect(w, r, "/?login_error="+apierr.CodeProviderDown, http.StatusFound)
		return
	}
	state, err1 := auth.RandomToken(24)
	nonce, err2 := auth.RandomToken(24)
	if err1 != nil || err2 != nil {
		apierr.Write(w, errors.Join(err1, err2))
		return
	}
	exp := time.Now().Add(10 * time.Minute)
	c.setCookie(w, centralStateCookie, state, exp)
	c.setCookie(w, centralNonceCookie, nonce, exp)
	http.Redirect(w, r, idp.AuthCodeURL(state, nonce), http.StatusFound)
}

func (c *central) callback(w http.ResponseWriter, r *http.Request) {
	sc, err1 := r.Cookie(centralStateCookie)
	nc, err2 := r.Cookie(centralNonceCookie)
	c.setCookie(w, centralStateCookie, "", time.Time{})
	c.setCookie(w, centralNonceCookie, "", time.Time{})
	code := r.URL.Query().Get("code")
	if err1 != nil || err2 != nil || sc.Value == "" || sc.Value != r.URL.Query().Get("state") || code == "" {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return
	}
	idp, err := c.Login.Provider(r.Context())
	if err != nil {
		http.Redirect(w, r, "/?login_error="+apierr.CodeUnauthorized, http.StatusFound)
		return
	}
	id, err := idp.Exchange(r.Context(), code, nc.Value)
	if err != nil {
		c.Log.Warn("login da central recusado pelo provedor", "err", err)
		http.Redirect(w, r, "/?login_error="+apierr.CodeUnauthorized, http.StatusFound)
		return
	}
	if !id.EmailVerified || !c.Admins.IsSuperAdmin(r.Context(), id.Email) {
		c.Log.Warn("login da central recusado: pessoa não é super admin")
		http.Redirect(w, r, "/?login_error="+apierr.CodeNotRegistered, http.StatusFound)
		return
	}
	cookie, exp, err := c.Login.CreateSession(r.Context(), id.Email, r.UserAgent())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	c.record(r, strings.ToLower(id.Email), "central.login", "", nil)
	c.setCookie(w, platform.CentralCookieName, cookie, exp)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (c *central) logout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(platform.CentralCookieName); err == nil {
		if a, err := c.Login.Lookup(r.Context(), ck.Value); err == nil {
			c.record(r, a.Email, "central.logout", "", nil)
		}
		_ = c.Login.DeleteSession(r.Context(), ck.Value)
	}
	c.setCookie(w, platform.CentralCookieName, "", time.Time{})
	w.WriteHeader(http.StatusNoContent)
}

// setupOpen: o primeiro acesso por token só existe enquanto a central não tem provedor de login ativo.
func (c *central) setupOpen(ctx context.Context) bool {
	return c.SetupToken != "" && c.SetupEmail != "" && !c.Login.Active(ctx)
}

func (c *central) setupStatus(w http.ResponseWriter, r *http.Request) {
	apierr.WriteJSON(w, http.StatusOK, map[string]bool{"open": c.setupOpen(r.Context())})
}

func (c *central) setup(w http.ResponseWriter, r *http.Request) {
	if !c.setupOpen(r.Context()) {
		apierr.Write(w, apierr.NotFound())
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := time.Now()
	if c.setupLimit.blocked(now) {
		apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, nil))
		return
	}
	a, b := sha256.Sum256([]byte(in.Token)), sha256.Sum256([]byte(c.SetupToken))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		c.setupLimit.fail(now)
		c.Log.Warn("primeiro acesso da central recusado: token inválido")
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeSetupInvalid, nil))
		return
	}
	cookie, exp, err := c.Login.CreateSession(r.Context(), c.SetupEmail, r.UserAgent())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	c.record(r, c.SetupEmail, "central.setup_login", "", nil)
	c.Log.Warn("primeiro acesso: sessão da central aberta com o token de configuração")
	c.setCookie(w, platform.CentralCookieName, cookie, exp)
	w.WriteHeader(http.StatusNoContent)
}

func (c *central) me(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	apierr.WriteJSON(w, http.StatusOK, a)
}

func (c *central) getLoginConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := c.Login.Config(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, cfg)
}

func (c *central) putLoginConfig(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in platform.CentralLoginConfig
	if !decode(w, r, &in) {
		return
	}
	if u, err := url.Parse(strings.TrimSpace(in.Issuer)); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, nil))
		return
	}
	if err := c.Login.SetConfig(r.Context(), in); err != nil {
		apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, nil))
		return
	}
	c.record(r, a.Email, "central.login_config", "", map[string]any{"issuer": in.Issuer, "enabled": in.Enabled})
	c.getLoginConfig(w, r)
}

func (c *central) testLogin(w http.ResponseWriter, r *http.Request) {
	if err := c.Login.Test(r.Context()); err != nil {
		if errors.Is(err, platform.ErrNoCentralLogin) {
			apierr.Write(w, apierr.NotFound())
			return
		}
		c.Log.Warn("teste do login da central falhou", "err", err)
		apierr.Write(w, apierr.New(http.StatusBadGateway, apierr.CodeProviderDown, nil))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *central) listSuperAdmins(w http.ResponseWriter, r *http.Request) {
	list, err := c.Admins.List(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (c *central) addSuperAdmin(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
	}
	if !decode(w, r, &in) {
		return
	}
	added, err := c.Admins.Add(r.Context(), a.Email, in.Email, in.DisplayName)
	if err != nil {
		apierr.Write(w, superAdminErr(err))
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, added)
}

func (c *central) removeSuperAdmin(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	if err := c.Admins.Remove(r.Context(), a.Email, r.PathValue("email")); err != nil {
		apierr.Write(w, superAdminErr(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func superAdminErr(err error) error {
	switch {
	case errors.Is(err, platform.ErrInvalidEmail):
		return apierr.BadRequest(err.Error(), nil)
	case errors.Is(err, platform.ErrSuperAdminExists), errors.Is(err, platform.ErrSuperAdminFixed), errors.Is(err, platform.ErrLastSuperAdmin):
		return apierr.Conflict(err.Error(), nil)
	case errors.Is(err, platform.ErrSuperAdminMissing):
		return apierr.NotFound()
	}
	return err
}

// centralSPA entrega os arquivos do frontend; a página inicial troca o aplicativo do tenant pelo da central (o mesmo pacote
// serve os dois, e só o host da central recebe esta versão).
func centralSPA(webFS fs.FS) http.Handler {
	files := spa(webFS, "")
	if webFS == nil {
		return files
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if st, err := fs.Stat(webFS, p); p != "" && err == nil && !st.IsDir() && p != "index.html" {
			files.ServeHTTP(w, r)
			return
		}
		raw, err := fs.ReadFile(webFS, "index.html")
		if err != nil {
			http.Error(w, "frontend não construído", http.StatusServiceUnavailable)
			return
		}
		page := strings.Replace(string(raw), "<averitor-app></averitor-app>", "<averitor-central></averitor-central>", 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(page))
	})
}
