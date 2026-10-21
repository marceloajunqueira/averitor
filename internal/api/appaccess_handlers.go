package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/settings"
)

// AppAccessAPI expõe o acesso aos apps publicados: as rotas de admin (visibilidade e concessões), o login dos apps
// (/apps-auth/*, sem sessão do Averitor) e as rotas internas do gateway (bearer).
type AppAccessAPI struct {
	Svc      *appaccess.Service
	Apps     *apps.Repo
	Settings *settings.Service
	// Logins é a instância do login dos apps (ForApps, com retorno em {PublicURL}/apps-auth/callback).
	Logins auth.Logins
	Keys   *gateway.Keys
	// Syncer (opcional) leva a política ao provedor de acesso externo.
	Syncer *appaccess.Syncer
	// Token é o bearer das rotas internas; vazio desliga o fluxo inteiro (sem gateway configurado).
	Token      string
	Heartbeats *appaccess.Heartbeats
	PublicURL  string
	// Fetch monta o snapshot de todos os tenants (multi-tenant); sem ele o snapshot é o da organização da requisição.
	Fetch func(ctx context.Context) (*gateway.Snapshot, string, error)
	// PublicURLFor devolve o endereço do tenant do contexto (multi-tenant); sem ele vale PublicURL.
	PublicURLFor func(ctx context.Context) string
	Secure       bool
	Audit        *audit.Recorder
	Log          *slog.Logger
	Now          func() time.Time
	consoleName  string
}

// Enabled diz se o gateway foi configurado (token e chave).
func (a *AppAccessAPI) Enabled() bool { return a.Token != "" && a.Keys != nil }

func (a *AppAccessAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *AppAccessAPI) consoleCookie() string {
	if a.consoleName != "" {
		return a.consoleName
	}
	return "averitor_apps_auth"
}

// MountManage registra as rotas de acesso, junto das da gestão da publicação (PublicationAPI.Extra): quem pode gerir a
// publicação (admin ou membro liberado) também define quem abre o app, exceto torná-lo público (só admin).
func (a *AppAccessAPI) MountManage(mux *http.ServeMux, g Guards, pa *PublicationAPI) {
	m := func(h appHandler) http.Handler { return g.Auth(pa.manager(h)) }
	mux.Handle("GET /api/v1/gateway/status", g.Admin(http.HandlerFunc(a.status)))
	mux.Handle("GET /api/v1/apps/{id}/publication/access", m(a.get))
	mux.Handle("PUT /api/v1/apps/{id}/publication/access", m(a.put))
	mux.Handle("POST /api/v1/apps/{id}/publication/access/sync", m(a.syncNow))
}

// MountPublic registra as rotas sem sessão: login dos apps e rotas internas do gateway.
func (a *AppAccessAPI) MountPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /apps-auth/start", a.start)
	mux.HandleFunc("GET /apps-auth/callback", a.callback)
	if a.Fetch == nil {
		a.MountInternal(mux)
	}
}

// MountInternal registra as rotas do gateway (snapshot e heartbeat). No multi-tenant elas vivem no host da central e o
// snapshot (Fetch) une todos os tenants.
func (a *AppAccessAPI) MountInternal(mux *http.ServeMux) {
	mux.HandleFunc("GET /internal/gateway/snapshot", a.internal(a.snapshot))
	mux.HandleFunc("POST /internal/gateway/heartbeat", a.internal(a.heartbeat))
}

func accessErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appaccess.ErrEmailInvalid):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessEmailInvalid, nil))
	case errors.Is(err, appaccess.ErrDomainNotAllowed):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessDomainNotAllowed, nil))
	case errors.Is(err, appaccess.ErrPublicNeedsConfirm):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessPublicNeedsConfirm, nil))
	case errors.Is(err, appaccess.ErrPublicAdminOnly):
		apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodeAccessPublicAdminOnly, nil))
	case errors.Is(err, appaccess.ErrNoDomains):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessNoDomains, nil))
	case errors.Is(err, appaccess.ErrAreaNotAllowed):
		apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodeAccessAreaNotAllowed, nil))
	case errors.Is(err, appaccess.ErrAreaInvalid):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessAreaInvalid, nil))
	case errors.Is(err, appaccess.ErrNoAreas):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessNoAreas, nil))
	case errors.Is(err, appaccess.ErrTooManyEmails):
		apierr.Write(w, apierr.BadRequest(apierr.CodeAccessTooManyEmails, map[string]any{"max": appaccess.MaxEmails}))
	case errors.Is(err, appaccess.ErrBadMode):
		apierr.Write(w, apierr.BadRequest("", map[string]any{"field": "mode"}))
	case errors.Is(err, appaccess.ErrExternalMode):
		apierr.Write(w, apierr.Conflict(apierr.CodeAccessExternal, nil))
	default:
		writeErr(w, err)
	}
}

// ---- gestão (admin ou membro liberado) ----

// status diz se o gateway está em uso (GATEWAY_TOKEN e GATEWAY_KEY definidos); a tela de Configurações
// só mostra os campos do login dos apps quando está.
func (a *AppAccessAPI) status(w http.ResponseWriter, _ *http.Request) {
	apierr.WriteJSON(w, http.StatusOK, map[string]bool{"enabled": a.Enabled()})
}

func (a *AppAccessAPI) get(w http.ResponseWriter, r *http.Request, app *apps.App) {
	u, _ := auth.FromContext(r.Context())
	v, err := a.Svc.Access(r.Context(), app.OrgID, u, app)
	if err != nil {
		accessErr(w, err)
		return
	}
	if a.Syncer != nil && !v.External {
		if v.Sync, err = a.Syncer.Status(r.Context(), app.ID); err != nil {
			accessErr(w, err)
			return
		}
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *AppAccessAPI) put(w http.ResponseWriter, r *http.Request, app *apps.App) {
	var in struct {
		Mode    string   `json:"mode"`
		AreaIDs []string `json:"areaIds"`
		Emails  []string `json:"emails"`
		Confirm bool     `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	u, _ := auth.FromContext(r.Context())
	if err := a.Svc.SetPolicy(r.Context(), app.OrgID, u, app, appaccess.PolicyInput{Mode: in.Mode, AreaIDs: in.AreaIDs, Emails: in.Emails, Confirm: in.Confirm}); err != nil {
		accessErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// syncNow tenta de novo, na hora, levar a política ao provedor de acesso e devolve o resultado.
func (a *AppAccessAPI) syncNow(w http.ResponseWriter, r *http.Request, app *apps.App) {
	if a.Syncer == nil {
		apierr.Write(w, apierr.Conflict(apierr.CodeAccessExternal, nil))
		return
	}
	if err := a.Syncer.SyncApp(r.Context(), app.OrgID, app.ID); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- login dos apps ----

func (a *AppAccessAPI) deniedURL(r *http.Request, reason, app string) string {
	q := url.Values{}
	if reason != "" {
		q.Set("reason", reason)
	}
	if app != "" {
		q.Set("app", app)
	}
	base := a.PublicURL
	if a.PublicURLFor != nil {
		base = a.PublicURLFor(r.Context())
	}
	u := strings.TrimRight(base, "/") + "/apps-auth/denied"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func (a *AppAccessAPI) setConsoleCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: a.consoleCookie(), Value: value, Path: "/apps-auth", HttpOnly: true, Secure: a.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

func (a *AppAccessAPI) warn(msg string, args ...any) {
	if a.Log != nil {
		a.Log.Warn(msg, args...)
	}
}

// start é o destino do redirecionamento do gateway: confere o pedido assinado, guarda state e nonce e leva ao provedor.
func (a *AppAccessAPI) start(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.Enabled() {
		http.Redirect(w, r, a.deniedURL(r, "unavailable", ""), http.StatusFound)
		return
	}
	q := r.URL.Query()
	st, err := a.Keys.VerifyState(q.Get("st"), a.now())
	if err != nil || st.Host != strings.ToLower(q.Get("host")) {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	org := orgOf(r)
	app, err := a.Svc.AppByHost(r.Context(), org, st.Host)
	if err != nil || app.Visibility != apps.VisibilityProtected {
		http.Error(w, "", http.StatusNotFound)
		return
	}
	cfg, err := a.Settings.Get(r.Context(), org)
	if err != nil || cfg.AppLoginConnectionID == "" {
		http.Redirect(w, r, a.deniedURL(r, "unavailable", app.Name), http.StatusFound)
		return
	}
	idp, _, err := a.Logins.Provider(r.Context(), org, cfg.AppLoginConnectionID)
	if err != nil {
		a.warn("login dos apps indisponível", "err", err)
		http.Redirect(w, r, a.deniedURL(r, "unavailable", app.Name), http.StatusFound)
		return
	}
	state, err1 := auth.RandomToken(24)
	nonce, err2 := auth.RandomToken(24)
	if err1 != nil || err2 != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	cookie, err := a.Keys.SignConsole(gateway.ConsoleCookie{State: state, Nonce: nonce, Host: st.Host, RD: st.RD, Exp: a.now().Add(gateway.StateTTL)})
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	a.setConsoleCookie(w, cookie, int(gateway.StateTTL.Seconds()))
	http.Redirect(w, r, idp.AuthCodeURL(state, nonce), http.StatusFound)
}

// callback é o retorno do provedor: confere state e nonce, e-mail verificado e domínio, avalia o acesso ao app e devolve a
// pessoa ao host com o ticket (ou à tela de acesso negado).
func (a *AppAccessAPI) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.Enabled() {
		http.Redirect(w, r, a.deniedURL(r, "unavailable", ""), http.StatusFound)
		return
	}
	q := r.URL.Query()
	ck, err := r.Cookie(a.consoleCookie())
	if err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	cc, err := a.Keys.VerifyConsole(ck.Value, a.now())
	if err != nil || subtle.ConstantTimeCompare([]byte(cc.State), []byte(q.Get("state"))) != 1 {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	a.setConsoleCookie(w, "", -1)
	org := orgOf(r)
	app, err := a.Svc.AppByHost(r.Context(), org, cc.Host)
	if err != nil || app.Visibility != apps.VisibilityProtected {
		http.Error(w, "", http.StatusNotFound)
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		http.Redirect(w, r, a.deniedURL(r, "login_failed", app.Name), http.StatusFound)
		return
	}
	cfg, err := a.Settings.Get(r.Context(), org)
	if err != nil || cfg.AppLoginConnectionID == "" {
		http.Redirect(w, r, a.deniedURL(r, "unavailable", app.Name), http.StatusFound)
		return
	}
	idp, domains, err := a.Logins.Provider(r.Context(), org, cfg.AppLoginConnectionID)
	if err != nil {
		http.Redirect(w, r, a.deniedURL(r, "unavailable", app.Name), http.StatusFound)
		return
	}
	id, err := idp.Exchange(r.Context(), q.Get("code"), cc.Nonce)
	if err != nil {
		a.warn("troca do código do login dos apps falhou", "err", err)
		http.Redirect(w, r, a.deniedURL(r, "login_failed", app.Name), http.StatusFound)
		return
	}
	if !id.EmailVerified {
		http.Redirect(w, r, a.deniedURL(r, "email_unverified", app.Name), http.StatusFound)
		return
	}
	if !auth.DomainAllowed(id.Email, domains) {
		http.Redirect(w, r, a.deniedURL(r, "domain", app.Name), http.StatusFound)
		return
	}
	ok, err := a.Svc.Authorize(r.Context(), org, app, id.Email)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Redirect(w, r, a.deniedURL(r, "", app.Name), http.StatusFound)
		return
	}
	jti, err := gateway.NewJTI()
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	ticket, err := a.Keys.IssueTicket(cc.Host, strings.ToLower(id.Email), id.Name, jti, a.now())
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	base, err := url.Parse(app.PublicURL)
	if err != nil || base.Host == "" {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	dest := url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/_averitor/callback", RawQuery: url.Values{"ticket": {ticket}, "rd": {gateway.SafeRD(cc.RD)}}.Encode()}
	http.Redirect(w, r, dest.String(), http.StatusFound)
}

// ---- rotas internas do gateway ----

// internal confere o bearer em tempo constante; sem token configurado, as rotas não existem.
func (a *AppAccessAPI) internal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.Enabled() {
			http.NotFound(w, r)
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(a.Token)) != 1 {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

func (a *AppAccessAPI) snapshot(w http.ResponseWriter, r *http.Request) {
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	if wait < 0 {
		wait = 0
	}
	if wait > 30 {
		wait = 30
	}
	var snap *gateway.Snapshot
	var tag string
	var changed bool
	var err error
	if a.Fetch != nil {
		snap, tag, changed, err = a.Svc.WaitFor(r.Context(), a.Fetch, r.Header.Get("If-None-Match"), time.Duration(wait)*time.Second)
	} else {
		snap, tag, changed, err = a.Svc.Wait(r.Context(), orgOf(r), r.Header.Get("If-None-Match"), time.Duration(wait)*time.Second)
	}
	if err != nil {
		if r.Context().Err() == nil {
			a.warn("não foi possível montar o snapshot de acesso", "err", err)
		}
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	w.Header().Set("ETag", tag)
	if !changed {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snap)
}

func (a *AppAccessAPI) heartbeat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version int64 `json:"version"`
		Hosts   []struct {
			Host     string `json:"host"`
			LastSeen string `json:"lastSeen"`
		} `json:"hosts"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	hosts := make(map[string]time.Time, len(in.Hosts))
	for _, h := range in.Hosts {
		if t, err := time.Parse(time.RFC3339, h.LastSeen); err == nil {
			hosts[strings.ToLower(h.Host)] = t
		}
	}
	if a.Heartbeats != nil {
		a.Heartbeats.Record(in.Version, hosts)
	}
	w.WriteHeader(http.StatusNoContent)
}
