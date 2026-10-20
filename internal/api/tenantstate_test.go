package api

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

func TestSuspendedTenantIsBlockedExceptMe(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	sessions := auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour)
	web := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/a.js": {Data: []byte("1")}}
	state := "active"
	h := Router(Deps{
		PublicURL: "https://acme.exemplo.com", BootstrapMail: "admin@acme.com",
		Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: &fakeIDP{}, Domains: acmeOnly},
		Sessions: sessions, Users: us, Web: web, Mode: "multi-tenant",
		TenantState: func(context.Context, string) string { return state },
	})
	u, err := us.Create(context.Background(), org, "maria@acme.com", "Maria", users.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	val, _, err := sessions.Create(context.Background(), u.ID, "t")
	if err != nil {
		t.Fatal(err)
	}
	sess := &http.Cookie{Name: auth.CookieName, Value: val}

	if rr := do(h, "GET", "/api/v1/me", sess); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"tenantState":"active"`) {
		t.Fatalf("ativo = %d %s", rr.Code, rr.Body)
	}
	state = "suspended"
	if rr := do(h, "GET", "/api/v1/me", sess); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"tenantState":"suspended"`) {
		t.Errorf("/me suspenso = %d %s", rr.Code, rr.Body)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/apps"}, {"POST", "/api/v1/apps"}, {"GET", "/auth/login"}, {"GET", "/auth/providers"},
		{"POST", "/hooks/x"}, {"GET", "/w/abc/"}, {"GET", "/t/abc"}, {"PUT", "/api/v1/me/language"},
	} {
		rr := do(h, c.method, c.path, sess)
		if rr.Code != 403 || !strings.Contains(rr.Body.String(), "tenant.suspended") {
			t.Errorf("%s %s suspenso = %d %s", c.method, c.path, rr.Code, rr.Body)
		}
	}
	// a SPA carrega para quem tem sessão (mostra "Ambiente suspenso"); quem não tem recebe a página neutra
	if rr := do(h, "GET", "/", sess); rr.Code != 200 || !strings.Contains(rr.Body.String(), "app") {
		t.Errorf("SPA com sessão = %d", rr.Code)
	}
	if rr := do(h, "GET", "/"); rr.Code != 404 || strings.Contains(rr.Body.String(), "app") {
		t.Errorf("SPA sem sessão = %d %s", rr.Code, rr.Body)
	}
	state = "removing"
	if rr := do(h, "GET", "/api/v1/apps", sess); rr.Code != 403 {
		t.Errorf("em remoção = %d", rr.Code)
	}
	state = "active"
	if rr := do(h, "GET", "/api/v1/apps", sess); rr.Code == 403 {
		t.Errorf("reativado continua bloqueado")
	}
}
