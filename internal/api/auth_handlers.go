package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/i18n"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

const (
	stateCookie    = "averitor_oidc_state"
	nonceCookie    = "averitor_oidc_nonce"
	providerCookie = "averitor_oidc_provider"
)

type handlers struct {
	Deps
	secure     bool
	setupLimit setupLimiter
}

func (h *handlers) setCookie(w http.ResponseWriter, name, value string, expires time.Time) {
	c := &http.Cookie{
		Name: name, Value: value, Path: h.BasePath + "/", Expires: expires,
		HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteLaxMode,
	}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// providers lista as formas de entrar para a tela de login (só nome e marca; nada sigiloso).
func (h *handlers) providers(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	opts, err := h.Logins.Options(r.Context(), orgID)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	if opts == nil {
		opts = []auth.LoginOption{}
	}
	apierr.WriteJSON(w, http.StatusOK, opts)
}

func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	id := r.URL.Query().Get("provider")
	if id == "" {
		opts, err := h.Logins.Options(r.Context(), orgID)
		if err != nil {
			apierr.Write(w, err)
			return
		}
		if len(opts) != 1 {
			http.Redirect(w, r, h.BasePath+"/", http.StatusFound) // a tela de login oferece a escolha
			return
		}
		id = opts[0].ID
	}
	idp, _, err := h.Logins.Provider(r.Context(), orgID, id)
	if errors.Is(err, auth.ErrNoLogin) {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err != nil {
		h.Log.Warn("provedor de login indisponível", "err", err)
		http.Redirect(w, r, h.BasePath+"/?login_error="+apierr.CodeProviderDown, http.StatusFound)
		return
	}
	state, err := auth.RandomToken(24)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	nonce, err := auth.RandomToken(24)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	exp := time.Now().Add(10 * time.Minute)
	h.setCookie(w, stateCookie, state, exp)
	h.setCookie(w, nonceCookie, nonce, exp)
	h.setCookie(w, providerCookie, id, exp)
	http.Redirect(w, r, idp.AuthCodeURL(state, nonce), http.StatusFound)
}

func (h *handlers) callback(w http.ResponseWriter, r *http.Request) {
	sc, err1 := r.Cookie(stateCookie)
	nc, err2 := r.Cookie(nonceCookie)
	pc, err3 := r.Cookie(providerCookie)
	h.setCookie(w, stateCookie, "", time.Time{})
	h.setCookie(w, nonceCookie, "", time.Time{})
	h.setCookie(w, providerCookie, "", time.Time{})
	if err1 != nil || err2 != nil || err3 != nil || sc.Value == "" || sc.Value != r.URL.Query().Get("state") {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return
	}
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	idp, allowed, err := h.Logins.Provider(r.Context(), orgID, pc.Value)
	if err != nil {
		h.Log.Warn("provedor de login indisponível", "err", err)
		http.Redirect(w, r, h.BasePath+"/?login_error="+apierr.CodeUnauthorized, http.StatusFound)
		return
	}
	id, err := idp.Exchange(r.Context(), code, nc.Value)
	if err != nil {
		h.Log.Warn("login recusado pelo provedor", "err", err)
		http.Redirect(w, r, h.BasePath+"/?login_error="+apierr.CodeUnauthorized, http.StatusFound)
		return
	}
	if !strings.EqualFold(id.Email, h.BootstrapMail) {
		switch {
		case len(allowed) == 0:
			// sem domínios no provedor, só entra quem já foi cadastrado em Usuários
			if _, err := h.Users.GetByEmail(r.Context(), orgID, id.Email); errors.Is(err, users.ErrNotFound) {
				h.Log.Warn("login recusado: pessoa não cadastrada")
				http.Redirect(w, r, h.BasePath+"/?login_error="+apierr.CodeNotRegistered, http.StatusFound)
				return
			} else if err != nil {
				apierr.Write(w, err)
				return
			}
		case !auth.DomainAllowed(id.Email, allowed):
			h.Log.Warn("login recusado: domínio não autorizado")
			http.Redirect(w, r, h.BasePath+"/?login_error="+apierr.CodeDomainNotAllowed, http.StatusFound)
			return
		}
	}
	u, err := h.Users.UpsertLogin(r.Context(), orgID, id.Email, id.Name, h.BootstrapMail)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	if id.Token != nil && h.GitTokens != nil {
		if err := h.GitTokens.Save(r.Context(), orgID, u.ID, pc.Value, id.Token); err != nil {
			h.Log.Warn("não foi possível guardar o token do Gitea da pessoa", "err", err)
		}
	}
	cookie, exp, err := h.Sessions.Create(r.Context(), u.ID, r.UserAgent())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	h.markLoginProven(r.Context(), orgID)
	h.setCookie(w, auth.CookieName, cookie, exp)
	http.Redirect(w, r, h.BasePath+"/", http.StatusFound)
}

func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.CookieName); err == nil {
		if err := h.Sessions.Delete(r.Context(), c.Value); err != nil && !errors.Is(err, auth.ErrNoSession) {
			h.Log.Warn("falha ao encerrar sessão", "err", err)
		}
	}
	h.setCookie(w, auth.CookieName, "", time.Time{})
	w.WriteHeader(http.StatusNoContent)
}

type meResponse struct {
	User struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
		Role  string `json:"role"`
	} `json:"user"`
	Areas []areaDTO `json:"areas"`
	// AdminAreaIDs são as áreas em que a pessoa é admin de área (o admin da organização administra todas e não precisa delas).
	AdminAreaIDs []string `json:"adminAreaIds"`
	// Language é o idioma da pessoa: o que ela escolheu ou, se ainda não escolheu, o padrão da instalação.
	// LanguageSet diz se a pessoa já tem a preferência gravada no perfil (senão a tela usa o idioma do navegador).
	Language    string `json:"language"`
	LanguageSet bool   `json:"languageSet"`
	// Mode é o modo da instalação ("standalone" ou "multi-tenant"); TenantState, o estado do tenant (ativo, suspenso...);
	// Platform diz se a pessoa vê as funções de operação da plataforma (servidor, fila, limites e IA): no standalone, o admin.
	Mode        string `json:"mode"`
	TenantState string `json:"tenantState"`
	Platform    bool   `json:"platform"`
}

func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	var resp meResponse
	resp.User.ID, resp.User.Email, resp.User.Name, resp.User.Role = u.ID, u.Email, u.Name, u.Role
	resp.Areas = []areaDTO{}
	resp.AdminAreaIDs = []string{}
	resp.Language = i18n.Default
	resp.Mode = h.mode()
	resp.TenantState = "active"
	if h.TenantState != nil {
		resp.TenantState = h.TenantState(r.Context(), u.OrgID)
	}
	resp.Platform = h.mode() == "standalone" && u.Role == users.RoleAdmin
	if h.Settings != nil {
		if st, err := h.Settings.Get(r.Context(), u.OrgID); err == nil {
			resp.Language = st.Language
		}
	}
	if i18n.Valid(u.Language) {
		resp.Language, resp.LanguageSet = u.Language, true
	}
	if h.Areas != nil {
		list, err := h.Areas.ListForUser(r.Context(), u.OrgID, u.ID)
		if u.Role == users.RoleAdmin && err == nil {
			list, err = h.Areas.List(r.Context(), u.OrgID)
		}
		if err != nil {
			apierr.Write(w, err)
			return
		}
		for _, a := range list {
			resp.Areas = append(resp.Areas, areaDTO{ID: a.ID, Name: a.Name, Slug: a.Slug})
		}
		if u.Role != users.RoleAdmin {
			if ids, err := h.Areas.AdminAreaIDs(r.Context(), u.OrgID, u.ID); err == nil {
				resp.AdminAreaIDs = ids
			}
		}
	}
	apierr.WriteJSON(w, http.StatusOK, resp)
}

// setLanguage grava o idioma preferido da pessoa no perfil dela.
func (h *handlers) setLanguage(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	var in struct {
		Language string `json:"language"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := h.Users.SetLanguage(r.Context(), u.OrgID, u.ID, in.Language); err != nil {
		if errors.Is(err, users.ErrBadLanguage) {
			apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
			return
		}
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setupLimiter barra tentativas em série do token de primeiro acesso: 5 erros por minuto, no total.
type setupLimiter struct {
	mu    sync.Mutex
	until time.Time
	fails []time.Time
}

func (l *setupLimiter) blocked(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return now.Before(l.until)
}

func (l *setupLimiter) fail(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.fails[:0]
	for _, t := range l.fails {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	l.fails = append(kept, now)
	if len(l.fails) >= 5 {
		l.until, l.fails = now.Add(time.Minute), nil
	}
}

// flagLoginProven marca que alguém já entrou por um provedor de login; até lá o primeiro acesso por token continua aberto.
const flagLoginProven = "login_proven"

func (h *handlers) markLoginProven(ctx context.Context, orgID string) {
	if h.Settings == nil {
		return
	}
	if done, err := h.Settings.Flag(ctx, orgID, flagLoginProven); err == nil && !done {
		_ = h.Settings.SetFlag(ctx, orgID, flagLoginProven)
	}
}

// setupOpen diz se o primeiro acesso por token está disponível: sem provedor ativo, ou com provedores que ninguém usou ainda.
func (h *handlers) setupOpen(ctx context.Context, orgID string) (bool, error) {
	if h.SetupToken == "" {
		return false, nil
	}
	opts, err := h.Logins.Options(ctx, orgID)
	if err != nil {
		return false, err
	}
	if len(opts) == 0 {
		return true, nil
	}
	if h.Settings == nil {
		return false, nil
	}
	proven, err := h.Settings.Flag(ctx, orgID, flagLoginProven)
	return err == nil && !proven, err
}

// setupStatus diz à tela de login se ela deve oferecer o primeiro acesso.
func (h *handlers) setupStatus(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	open, err := h.setupOpen(r.Context(), orgID)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]bool{"available": open})
}

// setup é o primeiro acesso: com o primeiro acesso aberto (setupOpen), o token da instalação (BOOTSTRAP_TOKEN)
// abre uma sessão do admin da instalação, para cadastrar ou consertar o login em Integrações.
func (h *handlers) setup(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	open, err := h.setupOpen(r.Context(), orgID)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	if !open {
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
	if h.setupLimit.blocked(now) {
		apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, nil))
		return
	}
	a, b := sha256.Sum256([]byte(in.Token)), sha256.Sum256([]byte(h.SetupToken))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		h.setupLimit.fail(now)
		h.Log.Warn("primeiro acesso recusado: token inválido")
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeSetupInvalid, nil))
		return
	}
	u, err := h.Users.UpsertLogin(r.Context(), orgID, h.BootstrapMail, "", h.BootstrapMail)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	cookie, exp, err := h.Sessions.Create(r.Context(), u.ID, r.UserAgent())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	h.Log.Warn("primeiro acesso: sessão do admin aberta com o token de configuração")
	h.setCookie(w, auth.CookieName, cookie, exp)
	w.WriteHeader(http.StatusNoContent)
}
