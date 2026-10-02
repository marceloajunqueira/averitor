package integration

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/api"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/users"
)

type stubIDP struct{ id auth.Identity }

func (s *stubIDP) AuthCodeURL(state, nonce string) string {
	return "https://gitea.test/a?state=" + state
}
func (s *stubIDP) Exchange(_ context.Context, code, _ string) (auth.Identity, error) {
	if code != "ok" {
		return auth.Identity{}, errors.New("código inválido")
	}
	return s.id, nil
}

func loginWith(t *testing.T, h http.Handler, extra ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/auth/login", nil))
	var st, nn, pv *http.Cookie
	for _, c := range rr.Result().Cookies() {
		switch c.Name {
		case "craftero_oidc_state":
			st = c
		case "craftero_oidc_nonce":
			nn = c
		case "craftero_oidc_provider":
			pv = c
		}
	}
	req := httptest.NewRequest("GET", "/auth/callback?code=ok&state="+st.Value, nil)
	req.AddCookie(st)
	req.AddCookie(nn)
	req.AddCookie(pv)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	return out
}

func TestFirstLoginRefusesUnauthorizedDomainAndCreatesUserWithoutAreas(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	us, ar := users.New(d), areas.NewRepo(d)
	idp := &stubIDP{}
	h := api.Router(api.Deps{
		PublicURL: "https://craftero.acme.com", BootstrapMail: "dono@outro.com", Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: idp, Domains: func(context.Context, string) ([]string, error) { return []string{"acme.com"}, nil }},
		Sessions: auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour), Users: us, Areas: ar,
	})

	// domínio não autorizado: recusado, sem usuário e sem sessão
	idp.id = auth.Identity{Subject: "1", Email: "eve@evil.com", Name: "Eve"}
	rr := loginWith(t, h)
	if rr.Code != http.StatusFound || !strings.Contains(rr.Header().Get("Location"), "auth.domain_not_allowed") {
		t.Fatalf("domínio recusado = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			t.Fatal("login recusado não pode criar sessão")
		}
	}
	if _, err := us.GetByEmail(ctx, org, "eve@evil.com"); !errors.Is(err, users.ErrNotFound) {
		t.Fatalf("usuário não deveria existir: %v", err)
	}

	// domínio autorizado: usuário criado como user, sem áreas
	idp.id = auth.Identity{Subject: "2", Email: "Maria@Acme.com", Name: "Maria"}
	rr = loginWith(t, h)
	if rr.Header().Get("Location") != "/" {
		t.Fatalf("login = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	u, err := us.GetByEmail(ctx, org, "maria@acme.com")
	if err != nil || u.Role != users.RoleUser {
		t.Fatalf("usuário = %+v %v", u, err)
	}
	if list, _ := ar.ListForUser(ctx, org, u.ID); len(list) != 0 {
		t.Fatalf("o novo usuário não tem áreas: %+v", list)
	}
	var sess *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == auth.CookieName {
			sess = c
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.AddCookie(sess)
	me := httptest.NewRecorder()
	h.ServeHTTP(me, req)
	if !strings.Contains(me.Body.String(), `"areas":[]`) {
		t.Fatalf("/me deve mostrar 'nenhuma área': %s", me.Body)
	}

	// o e-mail do primeiro admin da instalação entra mesmo fora da lista
	idp.id = auth.Identity{Subject: "3", Email: "dono@outro.com", Name: "Dono"}
	if rr := loginWith(t, h); rr.Header().Get("Location") != "/" {
		t.Fatalf("admin da instalação = %s", rr.Header().Get("Location"))
	}
	if a, err := us.GetByEmail(ctx, org, "dono@outro.com"); err != nil || a.Role != users.RoleAdmin {
		t.Fatalf("primeiro admin = %+v %v", a, err)
	}

	// domínio autorizado vale também para outra caixa de letras
	idp.id = auth.Identity{Subject: "4", Email: "JOAO@ACME.COM", Name: "João"}
	if rr := loginWith(t, h); rr.Header().Get("Location") != "/" {
		t.Fatalf("domínio em maiúsculas = %s", rr.Header().Get("Location"))
	}
}
