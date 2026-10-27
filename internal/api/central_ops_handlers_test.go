package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/wshosts"
)

func TestCentralOperationsListsServersTenantsAndSupportsFiltersAndSorting(t *testing.T) {
	e := newMovesEnv(t)
	ctx := context.Background()
	const g = int64(1) << 30
	_ = e.store.RecordStatus(ctx, e.a.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 6 * g, DiskTotal: 200 * g, DiskFree: 150 * g, CPUs: 4, CPUPercent: 25})
	id1 := e.createTenant(t, "acme", e.a.ID)
	id2 := e.createTenant(t, "beta", e.b.ID)
	for _, p := range [][]any{{id1, "app1", e.a.ID, 2 * g, 1}, {id2, "app2", e.b.ID, 6 * g, 1}} {
		if _, err := e.plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 'x', 'x')`, p[0], p[1], p[2], p[3], g, p[4]); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = e.plat.Write.Exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes, measured_at) VALUES (?, ?, 'x')`, id1, 9*g)

	code, m := e.call("GET", "/api/v1/central/operations", "")
	if code != 200 || m["refreshSeconds"].(float64) != 30 {
		t.Fatalf("operations = %d %v", code, m)
	}
	servers := m["servers"].([]any)
	if len(servers) != 3 { // local, a e b
		t.Fatalf("servidores = %v", servers)
	}
	var a map[string]any
	for _, s := range servers {
		if s.(map[string]any)["id"] == e.a.ID {
			a = s.(map[string]any)
		}
	}
	if a["tenants"].(float64) != 1 || a["running"].(float64) != 1 || a["cpu"].(map[string]any)["cores"].(float64) != 4 || a["cpu"].(map[string]any)["percent"].(float64) != 25 ||
		a["memory"].(map[string]any)["used"].(float64) != float64(10*g) || a["memory"].(map[string]any)["reserved"].(float64) != float64(2*g) || a["protecting"] != false {
		t.Fatalf("servidor a = %v", a)
	}
	tenants := m["tenants"].([]any)
	if len(tenants) != 2 || tenants[0].(map[string]any)["name"] != "acme" {
		t.Fatalf("por nome: %v", tenants)
	}
	if tenants[0].(map[string]any)["hostName"] != "a" || tenants[0].(map[string]any)["usage"].(map[string]any)["memory"].(map[string]any)["used"].(float64) != float64(2*g) {
		t.Fatalf("tenant acme = %v", tenants[0])
	}

	_, m = e.call("GET", "/api/v1/central/operations?sort=mem&order=desc", "")
	if first := m["tenants"].([]any)[0].(map[string]any); first["name"] != "beta" {
		t.Fatalf("maior memória primeiro: %v", first)
	}
	_, m = e.call("GET", "/api/v1/central/operations?sort=disk", "")
	if first := m["tenants"].([]any)[0].(map[string]any); first["name"] != "acme" {
		t.Fatalf("maior disco primeiro: %v", first)
	}
	_, m = e.call("GET", "/api/v1/central/operations?host="+e.b.ID, "")
	if got := m["tenants"].([]any); len(got) != 1 || got[0].(map[string]any)["name"] != "beta" {
		t.Fatalf("filtro por servidor: %v", got)
	}
	_, m = e.call("GET", "/api/v1/central/operations?tenant=ACM", "")
	if got := m["tenants"].([]any); len(got) != 1 || got[0].(map[string]any)["slug"] != "acme" {
		t.Fatalf("filtro por tenant: %v", got)
	}
}

func TestCentralOperationsHistoryAndAccess(t *testing.T) {
	e := newMovesEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, ago := range []time.Duration{30 * time.Hour, 2 * time.Hour, 10 * time.Minute} {
		_, _ = e.plat.Write.Exec(`INSERT INTO host_samples (host_id, ts, mem_used, mem_total, disk_used, disk_total, cpu_percent) VALUES (?, ?, 1, 2, 3, 4, 10)`, e.a.ID, now.Add(-ago).Format(time.RFC3339))
	}
	path := "/api/v1/central/operations/servers/" + e.a.ID + "/history"
	code, m := e.call("GET", path, "")
	if code != 200 || len(m["samples"].([]any)) != 2 {
		t.Fatalf("24 h = %d %v", code, m)
	}
	if _, m = e.call("GET", path+"?hours=1", ""); len(m["samples"].([]any)) != 1 {
		t.Fatalf("1 h = %v", m)
	}
	for _, h := range []string{"0", "25", "abc"} {
		if code, m := e.call("GET", path+"?hours="+h, ""); code != 400 || !strings.Contains(toJSON(m), "host.bad_hours") {
			t.Fatalf("hours=%s = %d %v", h, code, m)
		}
	}
	if code, _ := e.call("GET", "/api/v1/central/operations/servers/nao-existe/history", ""); code != 404 {
		t.Fatalf("servidor inexistente = %d", code)
	}

	// sem sessão de super admin não há acesso
	for _, p := range []string{"/api/v1/central/operations", path} {
		rr := httptest.NewRecorder()
		e.h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, p, nil))
		if rr.Code != http.StatusUnauthorized && rr.Code != http.StatusForbidden && rr.Code != http.StatusNotFound {
			t.Fatalf("%s sem sessão = %d", p, rr.Code)
		}
	}
	_ = ctx
}
