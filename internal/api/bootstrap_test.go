package api

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/users"
)

type toggleLogins struct{ on *bool }

func (l toggleLogins) Options(context.Context, string) ([]auth.LoginOption, error) {
	if *l.on {
		return []auth.LoginOption{{ID: "default", Name: "Login"}}, nil
	}
	return nil, nil
}

func (toggleLogins) Provider(context.Context, string, string) (auth.IdentityProvider, []string, error) {
	return nil, nil, auth.ErrNoLogin
}

func TestInviteGivesAScopedFirstAccessSession(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	if _, err := us.Create(ctx, org, "dono@acme.com", "Dono", users.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	if _, err := plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, 'acme', 'Acme', 'active', 'x')`, org); err != nil {
		t.Fatal(err)
	}
	invites := &platform.Invites{DB: plat}
	loginOn := false
	h := Router(Deps{
		PublicURL: "https://acme.exemplo.com", Org: orgctx.Single{OrgID: org}, Logins: toggleLogins{&loginOn},
		Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: us,
		Web: nil, Mode: "multi-tenant", Bootstrap: invites,
	})
	inv, err := invites.Create(ctx, org, "dono@acme.com", "ana@x.com")
	if err != nil {
		t.Fatal(err)
	}

	if rr := do(h, "GET", "/auth/invite?token=errado"); rr.Code != 302 || !strings.Contains(rr.Header().Get("Location"), "tenant.invite_invalid") {
		t.Fatalf("token errado = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	rr := do(h, "GET", "/auth/invite?token="+inv.Token)
	ck := cookieByName(rr, bootstrapCookie)
	if rr.Code != 302 || ck == nil || !ck.HttpOnly || !ck.Secure || ck.Domain != "" {
		t.Fatalf("resgate = %d cookie=%+v", rr.Code, ck)
	}
	if rr := do(h, "GET", "/auth/invite?token="+inv.Token); !strings.Contains(rr.Header().Get("Location"), "invite_invalid") {
		t.Error("o convite vale uma vez só")
	}

	if rr := do(h, "GET", "/api/v1/me", ck); rr.Code != 200 || !strings.Contains(rr.Body.String(), "dono@acme.com") {
		t.Errorf("/me = %d %s", rr.Code, rr.Body)
	}
	// alcança só o cadastro do login
	for _, p := range []string{"/api/v1/apps", "/api/v1/users", "/api/v1/recipes", "/api/v1/platform/info"} {
		if rr := do(h, "GET", p, ck); rr.Code != 403 || !strings.Contains(rr.Body.String(), "tenant.bootstrap_scope") {
			t.Errorf("GET %s = %d %s", p, rr.Code, rr.Body)
		}
	}
	if rr := do(h, "POST", "/api/v1/me/language", ck); rr.Code != 403 {
		t.Errorf("fora do escopo = %d", rr.Code)
	}
	if rr := do(h, "GET", "/api/v1/connections", ck); rr.Code == 401 || rr.Code == 403 {
		t.Errorf("a rota de conexões deveria passar pela sessão de primeiro acesso: %d", rr.Code)
	}
	// o cookie não vale em outro tenant
	other, _ := invites.Lookup(ctx, "outro", ck.Value)
	if other != nil {
		t.Error("sessão não pode valer em outro tenant")
	}

	// com o login ativo, a sessão de primeiro acesso morre
	loginOn = true
	if rr := do(h, "GET", "/api/v1/me", ck); rr.Code != 401 {
		t.Errorf("login ativo: /me = %d", rr.Code)
	}
	loginOn = false
	if rr := do(h, "GET", "/api/v1/me", ck); rr.Code != 401 {
		t.Errorf("a sessão não ressuscita: %d", rr.Code)
	}
}

func TestBootstrapScopeReachesTheGitHubAppRegistrationButNothingElse(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/v1/github-app/register", true},
		{"GET", "/api/v1/github-app/callback", true},
		{"GET", "/api/v1/github-app/authorized", true},
		{"POST", "/api/v1/github-app/register", false},
		{"GET", "/api/v1/github-app/outra", false},
		{"GET", "/api/v1/apps", false},
		{"GET", "/api/v1/users", false},
		{"GET", "/api/v1/connections", true},
	} {
		if got := bootstrapAllowed(c.method, c.path); got != c.want {
			t.Errorf("%s %s = %v, esperava %v", c.method, c.path, got, c.want)
		}
	}
}
