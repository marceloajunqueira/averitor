package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

type fakeIDP struct {
	id  auth.Identity
	err error
}

func (f *fakeIDP) AuthCodeURL(state, nonce string) string {
	return "https://gitea.test/authorize?state=" + state + "&nonce=" + nonce
}
func (f *fakeIDP) Exchange(_ context.Context, code, nonce string) (auth.Identity, error) {
	if code != "ok" || nonce == "" {
		return auth.Identity{}, errors.New("código inválido")
	}
	return f.id, f.err
}

// acmeOnly é o provedor com domínio autorizado: a pessoa é criada no primeiro login.
func acmeOnly(context.Context, string) ([]string, error) { return []string{"acme.com"}, nil }

func newRouter(t *testing.T, idp auth.IdentityProvider) (http.Handler, *users.Store, string) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	web := fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
	}
	return Router(Deps{
		PublicURL: "https://averitor.test", BootstrapMail: "admin@acme.com",
		Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: idp, Domains: acmeOnly},
		Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour),
		Users:    us, Web: web,
	}), us, org
}

func cookieByName(rr *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rr.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func do(h http.Handler, method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func loginFlow(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	rr := do(h, "GET", "/auth/login")
	if rr.Code != http.StatusFound {
		t.Fatalf("login = %d", rr.Code)
	}
	state, nonce := cookieByName(rr, stateCookie), cookieByName(rr, nonceCookie)
	if state == nil || nonce == nil || !state.HttpOnly || !state.Secure {
		t.Fatalf("cookies de estado ausentes ou inseguros: %v %v", state, nonce)
	}
	if !strings.Contains(rr.Header().Get("Location"), "state="+state.Value) {
		t.Fatal("redirect sem state")
	}
	cb := do(h, "GET", "/auth/callback?code=ok&state="+state.Value, state, nonce, cookieByName(rr, providerCookie))
	if cb.Code != http.StatusFound || cb.Header().Get("Location") != "/" {
		t.Fatalf("callback = %d %s", cb.Code, cb.Header().Get("Location"))
	}
	sess := cookieByName(cb, auth.CookieName)
	if sess == nil || !sess.HttpOnly || !sess.Secure || sess.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie de sessão ausente ou inseguro: %v", sess)
	}
	return sess
}

func TestLoginCreatesUserAndMeWorks(t *testing.T) {
	h, us, org := newRouter(t, &fakeIDP{id: auth.Identity{Subject: "1", Email: "Maria@Acme.com", Name: "Maria"}})
	sess := loginFlow(t, h)

	u, err := us.GetByEmail(context.Background(), org, "maria@acme.com")
	if err != nil || u.Role != users.RoleUser {
		t.Fatalf("usuário criado = %+v, %v", u, err)
	}
	rr := do(h, "GET", "/api/v1/me", sess)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"role":"user"`) || !strings.Contains(rr.Body.String(), "maria@acme.com") {
		t.Fatalf("/me = %d %s", rr.Code, rr.Body)
	}
}

func TestBootstrapAdminBecomesAdmin(t *testing.T) {
	h, _, _ := newRouter(t, &fakeIDP{id: auth.Identity{Email: "admin@acme.com", Name: "Admin"}})
	sess := loginFlow(t, h)
	if rr := do(h, "GET", "/api/v1/me", sess); !strings.Contains(rr.Body.String(), `"role":"admin"`) {
		t.Fatalf("/me = %s", rr.Body)
	}
}

func TestCallbackRejectsStateMismatchAndMissingCookies(t *testing.T) {
	h, _, _ := newRouter(t, &fakeIDP{id: auth.Identity{Email: "a@b.c"}})
	rr := do(h, "GET", "/auth/login")
	state, nonce := cookieByName(rr, stateCookie), cookieByName(rr, nonceCookie)
	prov := cookieByName(rr, providerCookie)
	if cb := do(h, "GET", "/auth/callback?code=ok&state=outro", state, nonce, prov); cb.Code != http.StatusBadRequest {
		t.Fatalf("state divergente = %d", cb.Code)
	}
	if cb := do(h, "GET", "/auth/callback?code=ok&state="+state.Value); cb.Code != http.StatusBadRequest {
		t.Fatalf("sem cookies = %d", cb.Code)
	}
}

func TestCallbackProviderFailureRedirectsWithoutSession(t *testing.T) {
	h, _, _ := newRouter(t, &fakeIDP{})
	rr := do(h, "GET", "/auth/login")
	state, nonce := cookieByName(rr, stateCookie), cookieByName(rr, nonceCookie)
	cb := do(h, "GET", "/auth/callback?code=ruim&state="+state.Value, state, nonce, cookieByName(rr, providerCookie))
	if cb.Code != http.StatusFound || !strings.Contains(cb.Header().Get("Location"), "login_error") || cookieByName(cb, auth.CookieName) != nil {
		t.Fatalf("falha do provedor = %d %s", cb.Code, cb.Header().Get("Location"))
	}
}

func TestMeRequiresAuthAndLogoutEndsSession(t *testing.T) {
	h, _, _ := newRouter(t, &fakeIDP{id: auth.Identity{Email: "m@acme.com"}})
	if rr := do(h, "GET", "/api/v1/me"); rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), `"code":"unauthorized"`) {
		t.Fatalf("/me anônimo = %d %s", rr.Code, rr.Body)
	}
	sess := loginFlow(t, h)
	if rr := do(h, "POST", "/auth/logout", sess); rr.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rr.Code)
	}
	if rr := do(h, "GET", "/api/v1/me", sess); rr.Code != http.StatusUnauthorized {
		t.Fatalf("sessão encerrada ainda vale: %d", rr.Code)
	}
}

func TestHealthzUnknownAPIAndSPA(t *testing.T) {
	h, _, _ := newRouter(t, &fakeIDP{})
	if rr := do(h, "GET", "/healthz"); rr.Code != 200 || rr.Body.String() != "ok" {
		t.Fatalf("healthz = %d %s", rr.Code, rr.Body)
	}
	if rr := do(h, "GET", "/api/v1/nada"); rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), `"code":"not_found"`) {
		t.Fatalf("api desconhecida = %d %s", rr.Code, rr.Body)
	}
	if rr := do(h, "GET", "/apps/x/detalhe"); rr.Code != 200 || !strings.Contains(rr.Body.String(), "app") {
		t.Fatalf("SPA fallback = %d %s", rr.Code, rr.Body)
	}
	rr := do(h, "GET", "/assets/app-1.js")
	if rr.Code != 200 || !strings.Contains(rr.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset = %d %v", rr.Code, rr.Header())
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("cabeçalhos de segurança ausentes")
	}
}

func TestBasePathPrefixesIndexAndRedirects(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte(`<html><head></head><script src="/assets/a.js"></script></html>`)}}
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	h := Router(Deps{
		PublicURL: "https://x.test/proxy/8081", BasePath: "/proxy/8081", BootstrapMail: "admin@acme.com",
		Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: &fakeIDP{}}, Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour),
		Users: users.New(d), Web: web,
	})
	for _, target := range []string{"/", "/admin/apps"} {
		body := do(h, "GET", target).Body.String()
		if !strings.Contains(body, `src="/proxy/8081/assets/a.js"`) || !strings.Contains(body, `<meta name="averitor-base" content="/proxy/8081">`) {
			t.Fatalf("%s sem prefixo: %s", target, body)
		}
	}
	if c := cookieByName(do(h, "GET", "/auth/login"), stateCookie); c == nil || c.Path != "/proxy/8081/" {
		t.Fatalf("cookie sem o caminho do prefixo: %+v", c)
	}
	if loc := do(h, "GET", "/auth/callback?code=x&state=y").Header().Get("Location"); loc != "" && !strings.HasPrefix(loc, "/proxy/8081/") {
		t.Fatalf("redirecionamento sem prefixo: %s", loc)
	}
}

// twoLogins oferece dois provedores; só o segundo restringe domínios.
type twoLogins struct{ idp auth.IdentityProvider }

func (twoLogins) Options(context.Context, string) ([]auth.LoginOption, error) {
	return []auth.LoginOption{{ID: "a", Name: "Gitea"}, {ID: "b", Name: "Google", Preset: "google"}}, nil
}

func (l twoLogins) Provider(_ context.Context, _, id string) (auth.IdentityProvider, []string, error) {
	switch id {
	case "a":
		return l.idp, nil, nil
	case "b":
		return l.idp, []string{"acme.com"}, nil
	}
	return nil, nil, auth.ErrNoLogin
}

func TestLoginWithSeveralProvidersAsksForChoiceAndAppliesPerProviderDomains(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	h := Router(Deps{
		PublicURL: "https://averitor.test", BootstrapMail: "admin@acme.com", Org: orgctx.Single{OrgID: org},
		Logins:   twoLogins{idp: &fakeIDP{id: auth.Identity{Email: "eve@evil.com", Name: "Eve"}}},
		Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: us,
	})
	list := do(h, "GET", "/auth/providers")
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"preset":"google"`) || !strings.Contains(list.Body.String(), `"name":"Gitea"`) {
		t.Fatalf("providers = %d %s", list.Code, list.Body)
	}
	if rr := do(h, "GET", "/auth/login"); rr.Code != http.StatusFound || rr.Header().Get("Location") != "/" || cookieByName(rr, stateCookie) != nil {
		t.Fatalf("sem escolha deveria voltar à tela de login: %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if rr := do(h, "GET", "/auth/login?provider=x"); rr.Code != http.StatusNotFound {
		t.Fatalf("provedor inexistente = %d", rr.Code)
	}
	callback := func(provider string) *httptest.ResponseRecorder {
		rr := do(h, "GET", "/auth/login?provider="+provider)
		state, nonce, prov := cookieByName(rr, stateCookie), cookieByName(rr, nonceCookie), cookieByName(rr, providerCookie)
		if state == nil || prov == nil || prov.Value != provider {
			t.Fatalf("login %s = %d", provider, rr.Code)
		}
		return do(h, "GET", "/auth/callback?code=ok&state="+state.Value, state, nonce, prov)
	}
	if cb := callback("a"); !strings.Contains(cb.Header().Get("Location"), "auth.not_registered") || cookieByName(cb, auth.CookieName) != nil {
		t.Fatalf("provedor sem domínios só aceita quem já está cadastrado: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if _, err := us.Preregister(context.Background(), org, "eve@evil.com", "Eve"); err != nil {
		t.Fatal(err)
	}
	if cb := callback("a"); cb.Code != http.StatusFound || cookieByName(cb, auth.CookieName) == nil {
		t.Fatalf("pessoa cadastrada deveria entrar: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if cb := callback("b"); !strings.Contains(cb.Header().Get("Location"), "auth.domain_not_allowed") || cookieByName(cb, auth.CookieName) != nil {
		t.Fatalf("domínio fora da lista do provedor deveria ser recusado: %d %s", cb.Code, cb.Header().Get("Location"))
	}
}

// noLogins imita uma instalação sem provedor de login ativo (ou, com opts, com eles).
type noLogins struct{ opts []auth.LoginOption }

func (n noLogins) Options(context.Context, string) ([]auth.LoginOption, error) { return n.opts, nil }
func (noLogins) Provider(context.Context, string, string) (auth.IdentityProvider, []string, error) {
	return nil, nil, auth.ErrNoLogin
}

func setupRouter(t *testing.T, token string, logins auth.Logins) (http.Handler, *users.Store, string) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	return Router(Deps{
		PublicURL: "https://averitor.test", BootstrapMail: "admin@acme.com", Org: orgctx.Single{OrgID: org}, Logins: logins,
		SetupToken: token, Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: us,
	}), us, org
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSetupTokenOpensTheAdminSessionOnlyWhileThereIsNoLoginProvider(t *testing.T) {
	token := "um-token-bem-longo-123"
	h, us, org := setupRouter(t, token, noLogins{})
	if rr := postJSON(h, "/auth/setup", `{"token":"errado"}`); rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), "auth.setup_invalid") {
		t.Fatalf("token errado = %d %s", rr.Code, rr.Body)
	}
	rr := postJSON(h, "/auth/setup", `{"token":"`+token+`"}`)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("token certo = %d %s", rr.Code, rr.Body)
	}
	sess := cookieByName(rr, auth.CookieName)
	if sess == nil || !sess.HttpOnly {
		t.Fatalf("cookie de sessão = %v", sess)
	}
	if me := do(h, "GET", "/api/v1/me", sess); !strings.Contains(me.Body.String(), `"role":"admin"`) || !strings.Contains(me.Body.String(), "admin@acme.com") {
		t.Fatalf("/me = %s", me.Body)
	}
	if u, err := us.GetByEmail(context.Background(), org, "admin@acme.com"); err != nil || u.Role != users.RoleAdmin {
		t.Fatalf("admin = %+v %v", u, err)
	}
}

func TestSetupIsClosedWhenDisabledOrWhenALoginProviderIsActive(t *testing.T) {
	body := `{"token":"um-token-bem-longo-123"}`
	h, _, _ := setupRouter(t, "", noLogins{})
	if rr := postJSON(h, "/auth/setup", body); rr.Code != http.StatusNotFound {
		t.Fatalf("sem token configurado = %d", rr.Code)
	}
	h, _, _ = setupRouter(t, "um-token-bem-longo-123", noLogins{opts: []auth.LoginOption{{ID: "a", Name: "Login"}}})
	if rr := postJSON(h, "/auth/setup", body); rr.Code != http.StatusNotFound || cookieByName(rr, auth.CookieName) != nil {
		t.Fatalf("com provedor ativo = %d", rr.Code)
	}
}

func TestSetupBlocksRepeatedWrongTokens(t *testing.T) {
	h, _, _ := setupRouter(t, "um-token-bem-longo-123", noLogins{})
	for i := 0; i < 5; i++ {
		if rr := postJSON(h, "/auth/setup", `{"token":"x`+strings.Repeat("y", i)+`"}`); rr.Code != http.StatusUnauthorized {
			t.Fatalf("tentativa %d = %d", i, rr.Code)
		}
	}
	if rr := postJSON(h, "/auth/setup", `{"token":"um-token-bem-longo-123"}`); rr.Code != http.StatusTooManyRequests {
		t.Fatalf("depois de 5 erros até o token certo espera: %d", rr.Code)
	}
}

// Sem domínios no provedor, a plataforma só aceita quem foi cadastrado em Usuários; o admin da instalação entra sempre.
func TestLoginWithoutDomainsOnlyAcceptsRegisteredPeople(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	build := func(email string) http.Handler {
		return Router(Deps{
			PublicURL: "https://averitor.test", BootstrapMail: "admin@acme.com", Org: orgctx.Single{OrgID: org},
			Logins:   auth.StaticLogins{IDP: &fakeIDP{id: auth.Identity{Email: email, Name: "X"}}},
			Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: us,
		})
	}
	attempt := func(h http.Handler) *httptest.ResponseRecorder {
		rr := do(h, "GET", "/auth/login")
		state, nonce := cookieByName(rr, stateCookie), cookieByName(rr, nonceCookie)
		return do(h, "GET", "/auth/callback?code=ok&state="+state.Value, state, nonce, cookieByName(rr, providerCookie))
	}

	cb := attempt(build("maria@acme.com"))
	if !strings.Contains(cb.Header().Get("Location"), "auth.not_registered") || cookieByName(cb, auth.CookieName) != nil {
		t.Fatalf("pessoa não cadastrada deveria ser recusada: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if _, err := us.GetByEmail(context.Background(), org, "maria@acme.com"); !errors.Is(err, users.ErrNotFound) {
		t.Fatalf("a recusa não pode criar o usuário: %v", err)
	}
	if _, err := us.Preregister(context.Background(), org, "maria@acme.com", "Maria"); err != nil {
		t.Fatal(err)
	}
	if cb := attempt(build("Maria@Acme.com")); cb.Code != http.StatusFound || cookieByName(cb, auth.CookieName) == nil {
		t.Fatalf("pessoa cadastrada deveria entrar: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	if cb := attempt(build("admin@acme.com")); cb.Code != http.StatusFound || cookieByName(cb, auth.CookieName) == nil {
		t.Fatalf("o admin da instalação entra mesmo sem cadastro: %d %s", cb.Code, cb.Header().Get("Location"))
	}
}
