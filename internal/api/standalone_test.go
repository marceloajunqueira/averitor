package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStandaloneMeExposesModeAndPlatformCapabilityOnlyToTheAdmin(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	read := func(c *http.Cookie) (map[string]any, string) {
		rr := e.call("GET", "/api/v1/me", c, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("/me = %d %s", rr.Code, rr.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m, rr.Body.String()
	}
	admin, raw := read(e.admin)
	if admin["mode"] != "standalone" || admin["platform"] != true || admin["tenantState"] != "active" {
		t.Errorf("admin = %v", admin)
	}
	if strings.Contains(strings.ToLower(raw), "tenant\":") && !strings.Contains(raw, "tenantState") {
		t.Errorf("a resposta não deve expor o conceito de tenant: %s", raw)
	}
	user, _ := read(e.user)
	if user["mode"] != "standalone" || user["platform"] != false {
		t.Errorf("pessoa comum = %v", user)
	}
}

func TestStandalonePlatformRoutesAreForTheAdminAndCentralRoutesDoNotExist(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.call("GET", "/api/v1/platform/info", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("anônimo = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/platform/info", e.user, nil); rr.Code != http.StatusForbidden {
		t.Errorf("pessoa comum = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/platform/info", e.admin, nil)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"standalone"`) {
		t.Errorf("admin = %d %s", rr.Code, rr.Body.String())
	}
	for _, p := range []string{"/api/v1/central/tenants", "/api/v1/central/me", "/api/v1/central/super-admins"} {
		if rr := e.call("GET", p, e.admin, nil); rr.Code != http.StatusNotFound {
			t.Errorf("%s no standalone = %d, esperava 404", p, rr.Code)
		}
	}
}

func TestRequirePlatformIsClosedOutsideStandalone(t *testing.T) {
	called := false
	h := requirePlatform("multi-tenant")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/platform/info", nil))
	if rr.Code != http.StatusForbidden || called {
		t.Errorf("nas rotas de tenant do multi-tenant o grupo platform deve ficar fechado: %d (chamado=%v)", rr.Code, called)
	}
}
