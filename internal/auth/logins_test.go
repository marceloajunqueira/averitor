package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/secrets"
)

func newLogins(t *testing.T) (*ConnLogins, *connections.Service, string) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{4}, 32))
	svc := connections.New(d, sl, nil)
	return &ConnLogins{Conns: svc, RedirectURL: "https://averitor.test/auth/callback"}, svc, org
}

// issuer sobe um emissor OIDC mínimo (só a descoberta) e conta quantas vezes ela foi pedida.
func issuer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		hits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys",
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestEnsureDefaultSeedsOnlyWhenThereIsNoLoginAndKeepsLegacyDomains(t *testing.T) {
	l, svc, org := newLogins(t)
	ctx := context.Background()
	cfg := config.OIDC{Issuer: "https://gitea.acme.com", ClientID: "cid", ClientSecret: "csecret"}
	if err := l.EnsureDefault(ctx, org, cfg, []string{"acme.com"}); err != nil {
		t.Fatal(err)
	}
	if err := l.EnsureDefault(ctx, org, cfg, nil); err != nil {
		t.Fatal(err)
	}
	opts, _ := l.Options(ctx, org)
	if len(opts) != 1 || opts[0].Name != "Login padrão" {
		t.Fatalf("opções = %+v", opts)
	}
	if secret, _ := svc.Credentials(ctx, org, opts[0].ID); secret != "csecret" {
		t.Fatalf("segredo = %q", secret)
	}
	list, _ := svc.List(ctx, org, connections.KindIdentity)
	if !strings.Contains(string(list[0].Config), `"allowedEmailDomains":["acme.com"]`) {
		t.Fatalf("config = %s", list[0].Config)
	}
}

func TestProviderBuildsOIDCFromTheConnectionAndCachesIt(t *testing.T) {
	l, svc, org := newLogins(t)
	ctx := context.Background()
	srv, hits := issuer(t)
	c, err := svc.Create(ctx, org, connections.Input{Kind: connections.KindIdentity, Provider: "oidc", Name: "Google", Credentials: "s1",
		Config: json.RawMessage(`{"issuer":"` + srv.URL + `","clientId":"cid","preset":"google","allowedEmailDomains":["acme.com"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	opts, _ := l.Options(ctx, org)
	if len(opts) != 1 || opts[0].Preset != "google" || opts[0].ID != c.ID {
		t.Fatalf("opções = %+v", opts)
	}
	idp, domains, err := l.Provider(ctx, org, c.ID)
	if err != nil || len(domains) != 1 || domains[0] != "acme.com" {
		t.Fatalf("provider: %v %v", domains, err)
	}
	if u := idp.AuthCodeURL("st", "no"); !strings.HasPrefix(u, srv.URL+"/authorize?") || !strings.Contains(u, "client_id=cid") || !strings.Contains(u, "state=st") {
		t.Fatalf("url = %s", u)
	}
	if _, _, err := l.Provider(ctx, org, c.ID); err != nil || *hits != 1 {
		t.Fatalf("a descoberta deve ficar em cache: %v hits=%d", err, *hits)
	}
	// trocar o segredo refaz o cliente
	if _, err := svc.Update(ctx, org, c.ID, connections.Input{Credentials: "s2"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Provider(ctx, org, c.ID); err != nil || *hits != 2 {
		t.Fatalf("depois de trocar o segredo: %v hits=%d", err, *hits)
	}
}

func TestProviderRejectsUnknownAndNonLoginConnections(t *testing.T) {
	l, svc, org := newLogins(t)
	ctx := context.Background()
	repo, _ := svc.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	for _, id := range []string{"naoexiste", repo.ID} {
		if _, _, err := l.Provider(ctx, org, id); !errors.Is(err, ErrNoLogin) {
			t.Errorf("%s: err = %v", id, err)
		}
	}
}

func TestTestIdentityChecksDiscovery(t *testing.T) {
	srv, _ := issuer(t)
	ok := connections.Connection{Config: json.RawMessage(`{"issuer":"` + srv.URL + `","clientId":"c"}`)}
	if err := TestIdentity(context.Background(), ok, ""); err != nil {
		t.Fatal(err)
	}
	bad := connections.Connection{Config: json.RawMessage(`{"issuer":"http://127.0.0.1:1","clientId":"c"}`)}
	if err := TestIdentity(context.Background(), bad, ""); err == nil {
		t.Fatal("emissor fora do ar deveria falhar")
	}
}

func TestForAppsOffersAndBuildsTheGitHubLoginWithTheAppsCallback(t *testing.T) {
	l, svc, org := newLogins(t)
	ctx := context.Background()
	gh, err := svc.Create(ctx, org, connections.Input{Kind: connections.KindIdentity, Provider: "github", Name: "GitHub",
		Config: []byte(`{"clientId":"id","allowedEmailDomains":["acme.com"]}`), Credentials: "s"})
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := issuer(t)
	ms, err := svc.Create(ctx, org, connections.Input{Kind: connections.KindIdentity, Provider: "oidc", Name: "Microsoft",
		Config: []byte(`{"issuer":"` + srv.URL + `","clientId":"id","preset":"microsoft"}`), Credentials: "s"})
	if err != nil {
		t.Fatal(err)
	}
	// o login do Averitor e o dos apps oferecem os dois; o dos apps volta em /apps-auth/callback
	if opts, _ := l.Options(ctx, org); len(opts) != 2 {
		t.Fatalf("login do Averitor = %+v", opts)
	}
	apps := &ConnLogins{Conns: svc, RedirectURL: "https://averitor.test/apps-auth/callback", ForApps: true}
	if opts, _ := apps.Options(ctx, org); len(opts) != 2 {
		t.Fatalf("login dos apps = %+v", opts)
	}
	ghIDP, domains, err := apps.Provider(ctx, org, gh.ID)
	if err != nil || len(domains) != 1 || domains[0] != "acme.com" {
		t.Fatalf("GitHub como login dos apps = %v %v", domains, err)
	}
	if u := ghIDP.AuthCodeURL("s", "n"); !strings.Contains(u, "redirect_uri=https%3A%2F%2Faveritor.test%2Fapps-auth%2Fcallback") {
		t.Fatalf("o GitHub dos apps precisa voltar ao callback dos apps: %s", u)
	}
	idp, _, err := apps.Provider(ctx, org, ms.ID)
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := idp.(*OIDC); !ok || !o.AssumeVerified {
		t.Fatalf("Microsoft sem a claim email_verified conta como verificado: %+v", idp)
	}
}
