package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

func newCentral(t *testing.T, idp auth.IdentityProvider, active bool) (http.Handler, *platform.CentralLogin) {
	t.Helper()
	d, err := platformdb.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return newCentralOn(t, d, idp, active, nil)
}

func newCentralOn(t *testing.T, d *db.DB, idp auth.IdentityProvider, active bool, mounts []func(*http.ServeMux, func(http.Handler) http.Handler)) (http.Handler, *platform.CentralLogin) {
	t.Helper()
	kr, _ := secrets.NewKeyring(bytes.Repeat([]byte{9}, 32))
	audit := &platform.Audit{DB: d}
	admins := &platform.SuperAdmins{DB: d, Audit: audit}
	if err := admins.SyncFixed(context.Background(), []string{"ana@acme.com", "bia@acme.com"}); err != nil {
		t.Fatal(err)
	}
	cl := &platform.CentralLogin{DB: d, Keyring: kr, Admins: admins, RedirectURL: "https://central.acme.com/central/auth/callback",
		Factory: func(context.Context, config.OIDC, string) (auth.IdentityProvider, error) { return idp, nil }}
	if active {
		if err := cl.SetConfig(context.Background(), platform.CentralLoginConfig{Issuer: "https://idp.acme.com", ClientID: "id", ClientSecret: "s", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	web := fstest.MapFS{"index.html": {Data: []byte("<html><averitor-app></averitor-app></html>")}, "assets/a.js": {Data: []byte("1")}}
	return CentralRouter(CentralDeps{PublicURL: "https://central.acme.com", Login: cl, Admins: admins, Audit: audit,
		SetupToken: "tok-primeiro-acesso", SetupEmail: "ana@acme.com", Web: web, Mounts: mounts}), cl
}

func centralDo(h http.Handler, method, path, cookie, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "central.acme.com"
	r.Header.Set("Origin", "https://central.acme.com")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func cookieValue(rr *httptest.ResponseRecorder, name string) string {
	for _, c := range rr.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 {
			return c.Name + "=" + c.Value
		}
	}
	return ""
}

func centralLogin(t *testing.T, h http.Handler, email string) string {
	t.Helper()
	rr := centralDo(h, "GET", "/central/auth/login", "", "")
	if rr.Code != http.StatusFound {
		t.Fatalf("login = %d %s", rr.Code, rr.Body)
	}
	state, nonce := cookieValue(rr, centralStateCookie), cookieValue(rr, centralNonceCookie)
	rr = centralDo(h, "GET", "/central/auth/callback?code=ok&state="+strings.TrimPrefix(state, centralStateCookie+"="), state+"; "+nonce, "")
	if rr.Code != http.StatusFound {
		t.Fatalf("callback = %d %s", rr.Code, rr.Body)
	}
	if loc := rr.Header().Get("Location"); strings.Contains(loc, "login_error") {
		return ""
	}
	return cookieValue(rr, platform.CentralCookieName)
}

func TestCentralLoginOnlyForSuperAdmins(t *testing.T) {
	idp := &fakeIDP{id: auth.Identity{Email: "Ana@Acme.com", Name: "Ana", EmailVerified: true}}
	h, _ := newCentral(t, idp, true)

	if rr := centralDo(h, "GET", "/api/v1/central/me", "", ""); rr.Code != 401 {
		t.Fatalf("sem sessão = %d", rr.Code)
	}
	sess := centralLogin(t, h, "ana@acme.com")
	if sess == "" {
		t.Fatal("super admin deveria entrar")
	}
	rr := centralDo(h, "GET", "/api/v1/central/me", sess, "")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"email":"ana@acme.com"`) || !strings.Contains(rr.Body.String(), `"source":"env"`) {
		t.Fatalf("/me = %d %s", rr.Code, rr.Body)
	}

	idp.id = auth.Identity{Email: "intruso@acme.com", EmailVerified: true}
	if centralLogin(t, h, "intruso@acme.com") != "" {
		t.Error("quem não é super admin não entra, mesmo autenticado no provedor")
	}
	idp.id = auth.Identity{Email: "ana@acme.com", EmailVerified: false}
	if centralLogin(t, h, "ana@acme.com") != "" {
		t.Error("e-mail não verificado não entra")
	}

	// callback com state trocado
	rr = centralDo(h, "GET", "/central/auth/login", "", "")
	st, nn := cookieValue(rr, centralStateCookie), cookieValue(rr, centralNonceCookie)
	if rr = centralDo(h, "GET", "/central/auth/callback?code=ok&state=outro", st+"; "+nn, ""); rr.Code != 400 {
		t.Errorf("state inválido = %d", rr.Code)
	}

	// logout invalida a sessão
	if rr = centralDo(h, "POST", "/central/auth/logout", sess, ""); rr.Code != 204 {
		t.Fatalf("logout = %d", rr.Code)
	}
	if rr = centralDo(h, "GET", "/api/v1/central/me", sess, ""); rr.Code != 401 {
		t.Errorf("depois do logout = %d", rr.Code)
	}
}

func TestCentralCookiesAreHostOnly(t *testing.T) {
	h, _ := newCentral(t, &fakeIDP{id: auth.Identity{Email: "ana@acme.com", EmailVerified: true}}, true)
	rr := centralDo(h, "GET", "/central/auth/login", "", "")
	for _, c := range rr.Result().Cookies() {
		if c.Domain != "" || !c.HttpOnly || !c.Secure {
			t.Errorf("cookie %s: Domain=%q HttpOnly=%v Secure=%v", c.Name, c.Domain, c.HttpOnly, c.Secure)
		}
	}
}

func TestCentralSetupTokenOnlyWhileNoActiveProvider(t *testing.T) {
	h, cl := newCentral(t, &fakeIDP{}, false)
	if rr := centralDo(h, "GET", "/central/auth/setup", "", ""); !strings.Contains(rr.Body.String(), `"open":true`) {
		t.Fatalf("status = %s", rr.Body)
	}
	if rr := centralDo(h, "POST", "/central/auth/setup", "", `{"token":"errado"}`); rr.Code != 401 {
		t.Fatalf("token errado = %d", rr.Code)
	}
	rr := centralDo(h, "POST", "/central/auth/setup", "", `{"token":"tok-primeiro-acesso"}`)
	if rr.Code != 204 {
		t.Fatalf("setup = %d %s", rr.Code, rr.Body)
	}
	sess := cookieValue(rr, platform.CentralCookieName)
	if r := centralDo(h, "GET", "/api/v1/central/me", sess, ""); r.Code != 200 {
		t.Fatalf("/me com sessão do setup = %d", r.Code)
	}

	// a configuração do provedor nunca devolve o segredo e, ativa, fecha o primeiro acesso
	body := `{"issuer":"https://idp.acme.com","clientId":"id","clientSecret":"s3gredo","enabled":true}`
	r := centralDo(h, "PUT", "/api/v1/central/login/config", sess, body)
	if r.Code != 200 || strings.Contains(r.Body.String(), "s3gredo") || !strings.Contains(r.Body.String(), `"hasSecret":true`) {
		t.Fatalf("config = %d %s", r.Code, r.Body)
	}
	if r := centralDo(h, "POST", "/api/v1/central/login/test", sess, ""); r.Code != 204 {
		t.Errorf("teste = %d", r.Code)
	}
	if !cl.Active(context.Background()) {
		t.Fatal("provedor deveria estar ativo")
	}
	if r := centralDo(h, "POST", "/central/auth/setup", "", `{"token":"tok-primeiro-acesso"}`); r.Code != 404 {
		t.Errorf("setup depois do provedor ativo = %d (deveria sumir)", r.Code)
	}
	if r := centralDo(h, "PUT", "/api/v1/central/login/config", sess, `{"issuer":"ftp://x","clientId":"a"}`); r.Code != 400 {
		t.Errorf("emissor inválido = %d", r.Code)
	}
}

func TestCentralSetupRateLimit(t *testing.T) {
	h, _ := newCentral(t, &fakeIDP{}, false)
	for i := 0; i < 5; i++ {
		centralDo(h, "POST", "/central/auth/setup", "", `{"token":"x"}`)
	}
	if rr := centralDo(h, "POST", "/central/auth/setup", "", `{"token":"tok-primeiro-acesso"}`); rr.Code != 429 {
		t.Errorf("depois de 5 erros = %d", rr.Code)
	}
}

func TestCentralSuperAdminsCRUD(t *testing.T) {
	idp := &fakeIDP{id: auth.Identity{Email: "ana@acme.com", EmailVerified: true}}
	h, _ := newCentral(t, idp, true)
	sess := centralLogin(t, h, "ana@acme.com")

	if rr := centralDo(h, "POST", "/api/v1/central/super-admins", sess, `{"email":"nao-e-email"}`); rr.Code != 400 || !strings.Contains(rr.Body.String(), "superadmin.invalid_email") {
		t.Errorf("e-mail inválido = %d %s", rr.Code, rr.Body)
	}
	if rr := centralDo(h, "POST", "/api/v1/central/super-admins", sess, `{"email":"carlos@acme.com","displayName":"Carlos"}`); rr.Code != 201 {
		t.Fatalf("adicionar = %d %s", rr.Code, rr.Body)
	}
	if rr := centralDo(h, "POST", "/api/v1/central/super-admins", sess, `{"email":"CARLOS@acme.com"}`); rr.Code != 409 || !strings.Contains(rr.Body.String(), "superadmin.exists") {
		t.Errorf("duplicado = %d %s", rr.Code, rr.Body)
	}
	rr := centralDo(h, "GET", "/api/v1/central/super-admins", sess, "")
	if rr.Code != 200 || strings.Count(rr.Body.String(), `"email"`) != 3 {
		t.Fatalf("lista = %d %s", rr.Code, rr.Body)
	}
	if rr := centralDo(h, "DELETE", "/api/v1/central/super-admins/bia@acme.com", sess, ""); rr.Code != 409 || !strings.Contains(rr.Body.String(), "superadmin.fixed") {
		t.Errorf("fixo = %d %s", rr.Code, rr.Body)
	}

	// o super admin removido perde a sessão na hora
	idp.id = auth.Identity{Email: "carlos@acme.com", EmailVerified: true}
	csess := centralLogin(t, h, "carlos@acme.com")
	if csess == "" {
		t.Fatal("carlos deveria entrar")
	}
	if rr := centralDo(h, "DELETE", "/api/v1/central/super-admins/carlos@acme.com", sess, ""); rr.Code != 204 {
		t.Fatalf("remover = %d %s", rr.Code, rr.Body)
	}
	if rr := centralDo(h, "GET", "/api/v1/central/me", csess, ""); rr.Code != 401 {
		t.Errorf("sessão de quem saiu = %d", rr.Code)
	}
	if rr := centralDo(h, "GET", "/api/v1/central/super-admins", "", ""); rr.Code != 401 {
		t.Errorf("sem sessão = %d", rr.Code)
	}
}

func TestCentralDoesNotExposeTenantRoutes(t *testing.T) {
	h, _ := newCentral(t, &fakeIDP{}, true)
	for _, p := range []string{"/api/v1/me", "/auth/login", "/api/v1/platform/info", "/w/x/", "/hooks/x"} {
		rr := centralDo(h, "GET", p, "", "")
		if rr.Code == 200 && !strings.Contains(rr.Body.String(), "central") {
			t.Errorf("%s não deveria existir na central (%d)", p, rr.Code)
		}
	}
	if rr := centralDo(h, "GET", "/api/v1/me", "", ""); rr.Code != 404 {
		t.Errorf("/api/v1/me na central = %d", rr.Code)
	}
}

func TestCentralServesTheCentralApp(t *testing.T) {
	h, _ := newCentral(t, &fakeIDP{}, true)
	for _, p := range []string{"/", "/tenants/abc"} {
		rr := centralDo(h, "GET", p, "", "")
		if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<averitor-central>") || strings.Contains(rr.Body.String(), "<averitor-app>") {
			t.Errorf("%s = %d %s", p, rr.Code, rr.Body)
		}
	}
	if rr := centralDo(h, "GET", "/assets/a.js", "", ""); rr.Body.String() != "1" {
		t.Errorf("asset = %q", rr.Body)
	}
}
