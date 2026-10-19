package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/connections"
)

func fakeGitHubOAuth(t *testing.T, emails string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("code") != "ok" || r.Form.Get("client_secret") != "csec" {
				w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
				_, _ = w.Write([]byte("error=bad_verification_code"))
				return
			}
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded") // o GitHub responde assim por padrão
			_, _ = w.Write([]byte("access_token=ghu_token&token_type=bearer"))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer ghu_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"id":99,"login":"maria","name":""}`))
		case "/user/emails":
			_, _ = w.Write([]byte(emails))
		case "/meta":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGitHubOAuthUsesPrimaryVerifiedEmail(t *testing.T) {
	srv := fakeGitHubOAuth(t, `[{"email":"x@outro.com","primary":false,"verified":true},{"email":"maria@acme.com","primary":true,"verified":true},{"email":"nao@acme.com","primary":false,"verified":false}]`)
	g := NewGitHubOAuth("cid", "csec", srv.URL, "https://averitor.test/auth/callback")
	if u := g.AuthCodeURL("st", "n"); !strings.HasPrefix(u, srv.URL+"/login/oauth/authorize?") || !strings.Contains(u, "client_id=cid") || !strings.Contains(u, "state=st") {
		t.Fatalf("url = %s", u)
	}
	id, err := g.Exchange(context.Background(), "ok", "")
	if err != nil || id.Email != "maria@acme.com" || id.Name != "maria" || id.Subject != "99" {
		t.Fatalf("identidade = %+v %v", id, err)
	}
	if _, err := g.Exchange(context.Background(), "ruim", ""); err == nil {
		t.Fatal("código recusado deveria falhar")
	}
}

func TestGitHubOAuthRefusesUnverifiedEmails(t *testing.T) {
	srv := fakeGitHubOAuth(t, `[{"email":"maria@acme.com","primary":true,"verified":false}]`)
	if _, err := NewGitHubOAuth("cid", "csec", srv.URL, "").Exchange(context.Background(), "ok", ""); err == nil {
		t.Fatal("e-mail não verificado não pode entrar")
	}
}

func TestGitHubLoginConnectionIsDisabledUntilEnabledAndDomainsAreOptional(t *testing.T) {
	l, svc, org := newLogins(t)
	ctx := context.Background()
	srv := fakeGitHubOAuth(t, `[]`)
	// outro login ligado, para poder desligar/ligar o do GitHub
	oidcSrv, _ := issuer(t)
	if _, err := svc.Create(ctx, org, connections.Input{Kind: connections.KindIdentity, Provider: "oidc", Name: "padrão", Credentials: "s",
		Config: json.RawMessage(`{"issuer":"` + oidcSrv.URL + `","clientId":"x"}`)}); err != nil {
		t.Fatal(err)
	}
	gh, err := svc.Create(ctx, org, connections.Input{Kind: connections.KindIdentity, Provider: "github", Name: "GitHub", Credentials: "csec",
		Config: json.RawMessage(`{"clientId":"cid","baseUrl":"` + srv.URL + `","preset":"github","enabled":false}`)})
	if err != nil {
		t.Fatal(err)
	}
	if opts, _ := l.Options(ctx, org); len(opts) != 1 || opts[0].Name != "padrão" {
		t.Fatalf("o login desligado não aparece: %+v", opts)
	}
	if _, _, err := l.Provider(ctx, org, gh.ID); err != ErrNoLogin {
		t.Fatalf("desligado = %v", err)
	}
	// sem domínios o login liga: nesse caso só entram pessoas já cadastradas (conferido no callback do portal)
	if _, err := svc.Update(ctx, org, gh.ID, connections.Input{Config: json.RawMessage(`{"clientId":"cid","baseUrl":"` + srv.URL + `","enabled":true}`)}); err != nil {
		t.Fatalf("ligar o login com GitHub sem domínios deve valer: %v", err)
	}
	if _, err := svc.Update(ctx, org, gh.ID, connections.Input{Config: json.RawMessage(`{"clientId":"cid","baseUrl":"` + srv.URL + `","enabled":true,"allowedEmailDomains":["acme.com"]}`)}); err != nil {
		t.Fatal(err)
	}
	idp, domains, err := l.Provider(ctx, org, gh.ID)
	if err != nil || len(domains) != 1 || !strings.HasPrefix(idp.AuthCodeURL("s", "n"), srv.URL+"/login/oauth/authorize") {
		t.Fatalf("provider = %v %v", domains, err)
	}
	if err := TestIdentity(ctx, *gh, ""); err != nil {
		t.Fatal(err)
	}
	// desligar o único provedor ligado que sobra é proibido
	oidcConn, _ := svc.List(ctx, org, connections.KindIdentity)
	for _, c := range oidcConn {
		if c.Provider == "oidc" {
			if _, err := svc.Update(ctx, org, c.ID, connections.Input{Config: json.RawMessage(`{"issuer":"` + oidcSrv.URL + `","clientId":"x","enabled":false}`)}); err != nil {
				t.Fatalf("há outro ligado, pode desligar: %v", err)
			}
		}
	}
	if _, err := svc.Update(ctx, org, gh.ID, connections.Input{Config: json.RawMessage(`{"clientId":"cid","baseUrl":"` + srv.URL + `","enabled":false}`)}); err != connections.ErrLastIdentity {
		t.Fatalf("desligar o último ligado: %v", err)
	}
	if err := svc.Delete(ctx, org, gh.ID); err != connections.ErrLastIdentity {
		t.Fatalf("excluir o último ligado: %v", err)
	}
}
