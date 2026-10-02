package auth

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/users"
)

func setup(t *testing.T) (*Sessions, *users.Store, string, *users.User) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	us := users.New(d)
	u, err := us.Create(context.Background(), org, "maria@acme.com", "Maria", users.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	return NewSessions(d, bytes.Repeat([]byte{9}, 32), time.Hour), us, org, u
}

func TestSessionRoundTripAndLogout(t *testing.T) {
	s, _, _, u := setup(t)
	ctx := context.Background()
	cookie, _, err := s.Create(ctx, u.ID, "curl/8")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Lookup(ctx, cookie)
	if err != nil || got != u.ID {
		t.Fatalf("Lookup = %q, %v", got, err)
	}
	_ = s.Delete(ctx, cookie)
	if _, err := s.Lookup(ctx, cookie); err == nil {
		t.Fatal("sessão apagada não pode valer")
	}
}

func TestSessionRejectsTamperedCookie(t *testing.T) {
	s, _, _, u := setup(t)
	ctx := context.Background()
	cookie, _, _ := s.Create(ctx, u.ID, "")
	id, sig, _ := strings.Cut(cookie, ".")
	for name, bad := range map[string]string{
		"assinatura trocada": id + "." + sig[:len(sig)-2] + "AA",
		"sem assinatura":     id,
		"lixo":               "abc.def",
		"vazio":              "",
	} {
		if _, err := s.Lookup(ctx, bad); err == nil {
			t.Errorf("%s: cookie inválido foi aceito", name)
		}
	}
}

func TestSessionExpires(t *testing.T) {
	s, _, _, u := setup(t)
	ctx := context.Background()
	cookie, _, _ := s.Create(ctx, u.ID, "")
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := s.Lookup(ctx, cookie); err == nil {
		t.Fatal("sessão vencida não pode valer")
	}
	if err := s.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteForUserRevokesAllSessions(t *testing.T) {
	s, _, _, u := setup(t)
	ctx := context.Background()
	c1, _, _ := s.Create(ctx, u.ID, "")
	c2, _, _ := s.Create(ctx, u.ID, "")
	_ = s.DeleteForUser(ctx, u.ID)
	for _, c := range []string{c1, c2} {
		if _, err := s.Lookup(ctx, c); err == nil {
			t.Fatal("todas as sessões do usuário devem cair")
		}
	}
}

func TestMiddlewareChain(t *testing.T) {
	s, us, org, u := setup(t)
	a := &Authenticator{Sessions: s, Users: us}
	admin, _ := us.Create(context.Background(), org, "adm@acme.com", "Adm", users.RoleAdmin)

	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := orgctx.Middleware(orgctx.Single{OrgID: org})(a.Middleware(RequireRole(users.RoleAdmin)(ok)))

	do := func(userID string) int {
		req := httptest.NewRequest("GET", "/", nil)
		if userID != "" {
			cookie, _, _ := s.Create(context.Background(), userID, "")
			req.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do(""); c != http.StatusUnauthorized {
		t.Errorf("anônimo: %d", c)
	}
	if c := do(u.ID); c != http.StatusForbidden {
		t.Errorf("user em rota de admin: %d", c)
	}
	if c := do(admin.ID); c != http.StatusNoContent {
		t.Errorf("admin: %d", c)
	}
}

func TestRandomToken(t *testing.T) {
	a, _ := RandomToken(16)
	b, _ := RandomToken(16)
	if a == b || len(a) < 20 {
		t.Fatalf("tokens devem ser aleatórios e longos: %q %q", a, b)
	}
}
