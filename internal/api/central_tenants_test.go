package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/users"
)

type tenantsEnv struct {
	h       http.Handler
	sess    string
	tenants *platform.Tenants
	stopped int
}

func newTenantsEnv(t *testing.T) *tenantsEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 8})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	e := &tenantsEnv{}
	audit := &platform.Audit{DB: plat}
	e.tenants = &platform.Tenants{
		Plat: plat, Pool: pool, Domain: "exemplo.com", Audit: audit,
		Hosts:   platform.NewHostIndex(plat, "central.acme.com"),
		Slugs:   &platform.Slugs{DB: plat, CentralHost: "central.acme.com"},
		Invites: &platform.Invites{DB: plat},
		Users:   users.New(pool.DB()),
		Hooks:   platform.Hooks{StopApps: func(context.Context, string) error { e.stopped++; return nil }},
	}
	ct := &CentralTenants{Tenants: e.tenants, Audit: audit}
	idp := &fakeIDP{id: auth.Identity{Email: "ana@acme.com", EmailVerified: true}}
	h, _ := newCentralOn(t, plat, idp, true, []func(*http.ServeMux, func(http.Handler) http.Handler){ct.Mount})
	e.h, e.sess = h, centralLogin(t, h, "ana@acme.com")
	return e
}

func (e *tenantsEnv) call(method, path, body string) (int, map[string]any) {
	rr := centralDo(e.h, method, path, e.sess, body)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func TestCentralTenantLifecycleOverHTTP(t *testing.T) {
	e := newTenantsEnv(t)

	if code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Acme","slug":"acme","adminEmails":[]}`); code != 400 || !strings.Contains(toJSON(m), "tenant.admin_required") {
		t.Fatalf("sem admin = %d %v", code, m)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Acme","slug":"www","adminEmails":["a@acme.com"]}`); code != 409 || !strings.Contains(toJSON(m), "tenant.slug_reserved") {
		t.Fatalf("slug reservado = %d %v", code, m)
	}
	code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Acme","slug":"acme","company":{"legalName":"Acme SA"},"adminEmails":["dono@acme.com"]}`)
	if code != 201 {
		t.Fatalf("criar = %d %v", code, m)
	}
	tn := m["tenant"].(map[string]any)
	id := tn["id"].(string)
	inv := m["invites"].([]any)[0].(map[string]any)
	if tn["state"] != "active" || tn["host"] != "acme.exemplo.com" || !strings.HasPrefix(inv["link"].(string), "https://acme.exemplo.com/auth/invite?token=") {
		t.Fatalf("tenant/convite = %v", m)
	}
	if code, _ := e.call("POST", "/api/v1/central/tenants", `{"name":"Outra","slug":"acme","adminEmails":["x@y.com"]}`); code != 409 {
		t.Errorf("slug em uso = %d", code)
	}

	code, m = e.call("GET", "/api/v1/central/tenants?q=acm", "")
	if code != 200 || m["total"].(float64) != 1 {
		t.Fatalf("lista = %d %v", code, m)
	}
	if code, m = e.call("GET", "/api/v1/central/tenants/"+id, ""); code != 200 || len(m["admins"].([]any)) != 1 || len(m["hosts"].([]any)) != 1 || strings.Contains(toJSON(m), "token") {
		t.Fatalf("detalhe = %d %v", code, m)
	}
	if code, _ = e.call("GET", "/api/v1/central/tenants/inexistente", ""); code != 404 {
		t.Errorf("inexistente = %d", code)
	}
	if code, _ = e.call("PATCH", "/api/v1/central/tenants/"+id, `{"name":"Acme Brasil"}`); code != 200 {
		t.Errorf("patch = %d", code)
	}
	if code, m = e.call("PUT", "/api/v1/central/tenants/"+id+"/admins", `{"emails":[]}`); code != 400 {
		t.Errorf("admins vazio = %d %v", code, m)
	}
	if code, _ = e.call("PUT", "/api/v1/central/tenants/"+id+"/admins", `{"emails":["novo@acme.com"]}`); code != 200 {
		t.Errorf("admins = %d", code)
	}

	// convites: reenviar e revogar
	code, m = e.call("POST", "/api/v1/central/tenants/"+id+"/invites", `{"email":"novo@acme.com"}`)
	if code != 201 || m["link"] == "" {
		t.Fatalf("convite = %d %v", code, m)
	}
	if code, _ = e.call("DELETE", "/api/v1/central/tenants/"+id+"/invites/"+m["id"].(string), ""); code != 204 {
		t.Errorf("revogar = %d", code)
	}
	if code, _ = e.call("DELETE", "/api/v1/central/tenants/"+id+"/invites/nao-existe", ""); code != 404 {
		t.Errorf("revogar inexistente = %d", code)
	}

	// suspender exige motivo
	if code, m = e.call("POST", "/api/v1/central/tenants/"+id+"/suspend", `{"reason":" "}`); code != 400 {
		t.Errorf("sem motivo = %d %v", code, m)
	}
	if code, _ = e.call("POST", "/api/v1/central/tenants/"+id+"/suspend", `{"reason":"inadimplência"}`); code != 202 || e.stopped != 1 {
		t.Errorf("suspender = %d paradas=%d", code, e.stopped)
	}
	if code, _ = e.call("POST", "/api/v1/central/tenants/"+id+"/suspend", `{"reason":"x"}`); code != 409 {
		t.Errorf("suspender de novo = %d", code)
	}
	if code, _ = e.call("POST", "/api/v1/central/tenants/"+id+"/reactivate", ``); code != 202 {
		t.Errorf("reativar = %d", code)
	}

	// renomear
	code, m = e.call("POST", "/api/v1/central/tenants/"+id+"/rename", `{"slug":"acme-br"}`)
	if code != 200 || m["warning"] == "" || m["oldHost"] != "acme.exemplo.com" {
		t.Fatalf("renomear = %d %v", code, m)
	}

	// remover: resumo, confirmação pelo slug e cancelamento
	if code, m = e.call("GET", "/api/v1/central/tenants/"+id+"/removal-summary", ""); code != 200 || m["repos"] == nil {
		t.Errorf("resumo = %d %v", code, m)
	}
	if code, m = e.call("POST", "/api/v1/central/tenants/"+id+"/remove", `{"reason":"contrato","confirm":"acme"}`); code != 400 || !strings.Contains(toJSON(m), "tenant.confirm_mismatch") {
		t.Errorf("confirmação do slug antigo = %d %v", code, m)
	}
	if code, _ = e.call("POST", "/api/v1/central/tenants/"+id+"/remove", `{"reason":"contrato","confirm":"acme-br"}`); code != 202 {
		t.Errorf("remover = %d", code)
	}
	if code, m = e.call("POST", "/api/v1/central/tenants/"+id+"/cancel-removal", ``); code != 200 || m["state"] != "suspended" {
		t.Errorf("cancelar = %d %v", code, m)
	}

	// tudo ficou na auditoria da central
	code, m = e.call("GET", "/api/v1/central/audit?tenant="+id, "")
	raw := toJSON(m)
	for _, a := range []string{"tenant.create", "tenant.suspend", "tenant.reactivate", "tenant.rename", "tenant.remove", "tenant.cancel_removal", "tenant.admins", "tenant.invite"} {
		if code != 200 || !strings.Contains(raw, a) {
			t.Errorf("auditoria sem %s: %d", a, code)
		}
	}
	if strings.Contains(raw, "token") {
		t.Error("a auditoria não pode conter token de convite")
	}
}

func TestCentralTenantsRequireASuperAdminSession(t *testing.T) {
	e := newTenantsEnv(t)
	for _, c := range [][2]string{{"GET", "/api/v1/central/tenants"}, {"POST", "/api/v1/central/tenants"}, {"GET", "/api/v1/central/audit"}} {
		if rr := centralDo(e.h, c[0], c[1], "", `{}`); rr.Code != 401 {
			t.Errorf("%s %s sem sessão = %d", c[0], c[1], rr.Code)
		}
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCentralJobsShowsTheLastRunPerTenantAndFiltersFailures(t *testing.T) {
	e := newTenantsEnv(t)
	code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Acme","slug":"acme","adminEmails":["dono@acme.com"]}`)
	if code != 201 {
		t.Fatalf("criar = %d %v", code, m)
	}
	id := m["tenant"].(map[string]any)["id"].(string)
	rec := platform.JobRecorder{DB: e.tenants.Plat}
	ctx := context.Background()
	rec.Record(ctx, id, "backup-diario", time.Now(), time.Second, nil)
	rec.Record(ctx, id, "disco", time.Now(), time.Second, errors.New("sem espaço"))

	code, m = e.call("GET", "/api/v1/central/jobs", "")
	if items, _ := m["items"].([]any); code != 200 || len(items) != 2 {
		t.Fatalf("jobs = %d %v", code, m)
	}
	code, m = e.call("GET", "/api/v1/central/jobs?failing=1&tenant=acme", "")
	items, _ := m["items"].([]any)
	if code != 200 || len(items) != 1 || items[0].(map[string]any)["job"] != "disco" || items[0].(map[string]any)["lastError"] != "sem espaço" {
		t.Fatalf("só as que falharam = %d %v", code, m)
	}
	if code, m = e.call("GET", "/api/v1/central/jobs?tenant=outro", ""); len(m["items"].([]any)) != 0 {
		t.Errorf("tenant inexistente = %v", m)
	}
}
