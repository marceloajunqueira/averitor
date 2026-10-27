package api

import (
	"fmt"
	"testing"
	"time"
)

func TestCentralTenantListCarriesUsageAndSortsByConsumption(t *testing.T) {
	e := newMovesEnv(t)
	const g = int64(1) << 30
	a := e.createTenant(t, "acme", "local")
	b := e.createTenant(t, "beta", "local")
	c := e.createTenant(t, "gama", "local")
	for _, p := range [][]any{{a, "app1", 2 * g}, {b, "app2", 6 * g}, {c, "app3", 1 * g}} {
		if _, err := e.plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES (?, ?, 'local', ?, 0, 1, 'x', 'x')`, p[0], p[1], p[2]); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = e.plat.Write.Exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes, created, measured_at) VALUES (?, ?, 3, 'x')`, c, 9*g)
	if code, m := e.call("PUT", "/api/v1/central/tenants/"+b+"/limits", `{"limits":{"memoryMb":7168}}`); code != 200 {
		t.Fatalf("PUT = %d %v", code, m)
	}

	names := func(path string) []string {
		code, m := e.call("GET", path, "")
		if code != 200 {
			t.Fatalf("%s = %d %v", path, code, m)
		}
		var out []string
		for _, it := range m["items"].([]any) {
			out = append(out, it.(map[string]any)["name"].(string))
		}
		return out
	}
	if got := names("/api/v1/central/tenants"); fmt.Sprint(got) != "[acme beta gama]" {
		t.Fatalf("padrão por nome: %v", got)
	}
	if got := names("/api/v1/central/tenants?sort=memory"); fmt.Sprint(got) != "[beta acme gama]" {
		t.Fatalf("por memória: %v", got)
	}
	if got := names("/api/v1/central/tenants?sort=disk"); fmt.Sprint(got) != "[gama acme beta]" && fmt.Sprint(got) != "[gama beta acme]" {
		t.Fatalf("por disco: %v", got)
	}

	_, m := e.call("GET", "/api/v1/central/tenants?sort=memory", "")
	first := m["items"].([]any)[0].(map[string]any)
	usage := first["usage"].(map[string]any)
	if first["hostName"] != "Servidor local" && first["hostId"] != "local" {
		t.Fatalf("servidor = %v", first)
	}
	if mem := usage["memory"].(map[string]any); mem["used"].(float64) != float64(6*g) || mem["limit"].(float64) != float64(7*g) || mem["band"].(float64) != 80 {
		t.Fatalf("memória do beta: %v (6 de 7 GiB = 85%%, faixa 80)", mem)
	}
	last := m["items"].([]any)[2].(map[string]any)["usage"].(map[string]any)
	if last["measuredAt"] != "x" {
		t.Fatalf("medido = %v", last["measuredAt"])
	}
	// sem uso medido e sem colocação: "medindo" (measuredAt vazio) e nenhum limite
	d := e.createTenant(t, "delta", "local")
	_, m = e.call("GET", "/api/v1/central/tenants?q=delta", "")
	if u := m["items"].([]any)[0].(map[string]any)["usage"].(map[string]any); u["measuredAt"] != "" || u["hasLimits"] != false {
		t.Fatalf("tenant novo: %v (%s)", u, d)
	}
}

func TestCentralTenantListStaysFastWithFiftyTenants(t *testing.T) {
	e := newMovesEnv(t)
	for i := 0; i < 50; i++ {
		e.createTenant(t, fmt.Sprintf("tenant-%02d", i), "local")
	}
	start := time.Now()
	code, m := e.call("GET", "/api/v1/central/tenants?sort=memory", "")
	took := time.Since(start)
	if code != 200 || len(m["items"].([]any)) != 50 {
		t.Fatalf("lista = %d (%d itens)", code, len(m["items"].([]any)))
	}
	if took > 2*time.Second {
		t.Fatalf("a lista levou %s (limite 2 s)", took)
	}
}
