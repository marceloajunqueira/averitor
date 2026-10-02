package api

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// fakeGitHub responde à conversão do manifesto como o GitHub faz.
func fakeGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("code") != "auth-ok" || r.Form.Get("client_secret") != "csecret-xyz" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_tok", "refresh_token": "ghr_tok", "expires_in": 28800})
			return
		case r.URL.Path == "/user" && r.Header.Get("Authorization") == "Bearer ghu_tok":
			_, _ = w.Write([]byte(`{"login":"maria"}`))
			return
		case r.Method != http.MethodPost || r.URL.Path != "/app-manifests/codigo-ok/conversions":
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 4242, "slug": "craftero-acme", "name": "Craftero acme", "client_id": "Iv1.abc", "client_secret": "csecret-xyz",
			"pem": "-----BEGIN RSA PRIVATE KEY-----\nSEGREDO\n-----END RSA PRIVATE KEY-----", "webhook_secret": "w",
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

var stateRe = regexp.MustCompile(`state=([^"&]+)`)

func TestGitHubAppManifestFlowCreatesRepoAndDisabledLogin(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	gh := fakeGitHub(t)

	if rr := e.call("GET", "/api/v1/github-app/register?org=acme", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/github-app/register?org=../x", e.admin, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("org inválida = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/github-app/register?org=acme&baseUrl="+url.QueryEscape(gh.URL), e.admin, nil)
	body := rr.Body.String()
	if rr.Code != 200 || !strings.Contains(body, gh.URL+"/organizations/acme/settings/apps/new?state=") {
		t.Fatalf("register = %d %s", rr.Code, body)
	}
	if csp := rr.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action "+gh.URL) || strings.Contains(csp, "'unsafe-inline'") {
		t.Fatalf("CSP = %q", csp)
	}
	if !regexp.MustCompile(`&#34;name&#34;:&#34;Craftero-[a-z0-9]{9}&#34;`).MatchString(body) {
		t.Errorf("nome do App sem o sufixo aleatório: %s", body)
	}
	for _, want := range []string{"&#34;administration&#34;:&#34;write&#34;", "&#34;emails&#34;:&#34;read&#34;", "https://craftero.test/api/v1/github-app/callback", "https://craftero.test/auth/callback"} {
		if !strings.Contains(body, want) {
			t.Errorf("manifesto sem %s", want)
		}
	}
	state, _ := url.QueryUnescape(html.UnescapeString(stateRe.FindStringSubmatch(body)[1]))

	// estado adulterado ou código inválido: volta à tela de integrações com erro e nada é criado
	for _, q := range []string{"code=codigo-ok&state=x." + "y", "code=codigo-ok", "code=outro&state=" + url.QueryEscape(state)} {
		cb := e.call("GET", "/api/v1/github-app/callback?"+q, e.admin, nil)
		if cb.Code != http.StatusFound || !strings.Contains(cb.Header().Get("Location"), "github_app=error") {
			t.Fatalf("%s = %d %s", q, cb.Code, cb.Header().Get("Location"))
		}
	}
	if list := e.call("GET", "/api/v1/connections", e.admin, nil); strings.Contains(list.Body.String(), "GitHub App") {
		t.Fatalf("nada deveria ter sido criado: %s", list.Body)
	}

	cb := e.call("GET", "/api/v1/github-app/callback?code=codigo-ok&state="+url.QueryEscape(state), e.admin, nil)
	if cb.Code != http.StatusFound || cb.Header().Get("Location") != gh.URL+"/apps/craftero-acme/installations/new" {
		t.Fatalf("callback = %d %s", cb.Code, cb.Header().Get("Location"))
	}
	list := e.call("GET", "/api/v1/connections", e.admin, nil).Body.String()
	for _, secret := range []string{"csecret-xyz", "SEGREDO"} {
		if strings.Contains(list, secret) {
			t.Fatalf("a listagem vazou %s", secret)
		}
	}
	type conn struct {
		Kind, Provider, Name string
		Config               map[string]any
		CredentialsSet       bool
	}
	var conns []conn
	if err := json.Unmarshal([]byte(list), &conns); err != nil {
		t.Fatal(err)
	}
	var repo, login *conn
	for i := range conns {
		switch conns[i].Kind {
		case "repo":
			repo = &conns[i]
		case "identity":
			login = &conns[i]
		}
	}
	if repo == nil || repo.Config["authMode"] != "app" || repo.Config["appId"] != "4242" || repo.Config["org"] != "acme" || !repo.CredentialsSet {
		t.Fatalf("integração de origem = %+v", repo)
	}
	if login == nil || login.Provider != "github" || login.Config["enabled"] != false || login.Config["clientId"] != "Iv1.abc" || !login.CredentialsSet {
		t.Fatalf("login = %+v", login)
	}

	// a mesma URL de estado vencida/de outra pessoa não vale: o código só serve uma vez no GitHub, e o estado é da sessão
	if cb := e.call("GET", "/api/v1/github-app/callback?code=codigo-ok&state="+url.QueryEscape(state), e.user, nil); cb.Code != http.StatusForbidden {
		t.Fatalf("user = %d", cb.Code)
	}
}

func TestGitHubAppPersonalAccountFlowAuthorizesTheOwnerAfterInstall(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	gh := fakeGitHub(t)

	rr := e.call("GET", "/api/v1/github-app/register?baseUrl="+url.QueryEscape(gh.URL), e.admin, nil)
	body := rr.Body.String()
	if rr.Code != 200 || !strings.Contains(body, gh.URL+"/settings/apps/new?state=") {
		t.Fatalf("register = %d %s", rr.Code, body)
	}
	for _, want := range []string{"&#34;request_oauth_on_install&#34;:true", "https://craftero.test/api/v1/github-app/authorized"} {
		if !strings.Contains(body, want) {
			t.Errorf("manifesto sem %s", want)
		}
	}
	if strings.Contains(body, "setup_url") {
		t.Error("em conta pessoal o setup_url é ignorado pelo GitHub e não deve ir no manifesto")
	}
	state, _ := url.QueryUnescape(html.UnescapeString(stateRe.FindStringSubmatch(body)[1]))

	// antes de converter, não há o que autorizar
	if cb := e.call("GET", "/api/v1/github-app/authorized?code=auth-ok&installation_id=5", e.admin, nil); !strings.Contains(cb.Header().Get("Location"), "github_app=error") {
		t.Fatalf("sem integração pendente: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	cb := e.call("GET", "/api/v1/github-app/callback?code=codigo-ok&state="+url.QueryEscape(state), e.admin, nil)
	if cb.Code != http.StatusFound || cb.Header().Get("Location") != gh.URL+"/apps/craftero-acme/installations/new" {
		t.Fatalf("callback = %d %s", cb.Code, cb.Header().Get("Location"))
	}

	// depois da instalação o GitHub devolve o código de autorização do dono
	if bad := e.call("GET", "/api/v1/github-app/authorized?code=errado&installation_id=5", e.admin, nil); !strings.Contains(bad.Header().Get("Location"), "github_app=error") {
		t.Fatalf("código recusado: %d %s", bad.Code, bad.Header().Get("Location"))
	}
	ok := e.call("GET", "/api/v1/github-app/authorized?code=auth-ok&installation_id=5", e.admin, nil)
	if ok.Code != http.StatusFound || !strings.Contains(ok.Header().Get("Location"), "github_installed=1") {
		t.Fatalf("authorized = %d %s", ok.Code, ok.Header().Get("Location"))
	}
	list := e.call("GET", "/api/v1/connections", e.admin, nil).Body.String()
	for _, secret := range []string{"csecret-xyz", "SEGREDO", "ghu_tok", "ghr_tok"} {
		if strings.Contains(list, secret) {
			t.Fatalf("a listagem vazou %s", secret)
		}
	}
	for _, want := range []string{`"login":"maria"`, `"installationId":"5"`, `"appId":"4242"`} {
		if !strings.Contains(list, want) {
			t.Errorf("integração sem %s: %s", want, list)
		}
	}
	if strings.Contains(list, `"org"`) {
		t.Errorf("conta pessoal não tem organização: %s", list)
	}
	// já autorizada: uma segunda chegada não encontra integração pendente
	if again := e.call("GET", "/api/v1/github-app/authorized?code=auth-ok&installation_id=5", e.admin, nil); !strings.Contains(again.Header().Get("Location"), "github_app=error") {
		t.Fatalf("segunda autorização: %d %s", again.Code, again.Header().Get("Location"))
	}
}
