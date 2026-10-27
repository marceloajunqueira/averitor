package api

import (
	"strings"
	"testing"
)

func TestCentralTenantLimitsOverHTTP(t *testing.T) {
	e := newMovesEnv(t)
	id := e.createTenant(t, "acme", "local")
	path := "/api/v1/central/tenants/" + id + "/limits"

	code, m := e.call("GET", path, "")
	if code != 200 || m["usage"].(map[string]any)["hasLimits"] != false {
		t.Fatalf("sem cota = %d %v", code, m)
	}
	if code, _ := e.call("GET", "/api/v1/central/tenants/nao-existe/limits", ""); code != 404 {
		t.Fatalf("tenant inexistente = %d", code)
	}
	for _, bad := range []string{`{"limits":{"memoryMb":0}}`, `{"limits":{"maxRunning":-1}}`} {
		if code, m := e.call("PUT", path, bad); code != 400 || !strings.Contains(toJSON(m), "tenant.limit_invalid") {
			t.Fatalf("%s = %d %v", bad, code, m)
		}
	}
	code, m = e.call("PUT", path, `{"limits":{"memoryMb":4096,"cpuMillis":4000,"maxRunning":3}}`)
	if code != 200 {
		t.Fatalf("PUT = %d %v", code, m)
	}
	lim := m["limits"].(map[string]any)
	if lim["memoryMb"].(float64) != 4096 || lim["diskMb"] != nil || lim["maxRunning"].(float64) != 3 {
		t.Fatalf("limites = %v", lim)
	}
	use := m["usage"].(map[string]any)
	if use["running"].(map[string]any)["limit"].(float64) != 3 || use["disk"].(map[string]any)["limit"] != nil || m["overLimit"] != false || m["overcommit"] != nil {
		t.Fatalf("uso = %v", m)
	}
	if len(e.overcommits) != 0 {
		t.Fatalf("não há sobrealocação: %+v", e.overcommits)
	}

	// substitui: campo ausente remove o limite
	code, m = e.call("PUT", path, `{"limits":{"maxRunning":2}}`)
	if code != 200 || m["limits"].(map[string]any)["memoryMb"] != nil {
		t.Fatalf("substituir = %d %v", code, m)
	}
	if code, m := e.call("GET", "/api/v1/central/audit?action=tenant.limits", ""); code != 200 || !strings.Contains(toJSON(m), "tenant.limits") || strings.Contains(toJSON(m), "secret") {
		t.Fatalf("auditoria = %d %v", code, m)
	}
	if code, m := e.call("GET", "/api/v1/central/tenants/"+id, ""); code != 200 || m["limits"].(map[string]any)["maxRunning"].(float64) != 2 || m["usage"] == nil {
		t.Fatalf("detalhe = %d %v", code, m)
	}
}

func TestCentralLimitsWarnAboutOvercommitWithoutBlocking(t *testing.T) {
	e := newMovesEnv(t)
	id := e.createTenant(t, "acme", e.a.ID) // o servidor a tem 16 GiB e limite de 90%: 14,4 GiB
	code, m := e.call("PUT", "/api/v1/central/tenants/"+id+"/limits", `{"limits":{"memoryMb":20480}}`)
	if code != 200 || m["overcommit"] == nil {
		t.Fatalf("PUT = %d %v", code, m)
	}
	o := m["overcommit"].(map[string]any)
	if o["hostName"] != "a" || o["committedBytes"].(float64) <= o["capacityBytes"].(float64) || len(e.overcommits) != 1 {
		t.Fatalf("sobrealocação = %v (%d avisos)", o, len(e.overcommits))
	}
}

func TestCentralCreateTenantWithLimits(t *testing.T) {
	e := newMovesEnv(t)
	if code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Zeta","slug":"zeta","adminEmails":["a@zeta.com"],"limits":{"maxCreated":0}}`); code != 400 || !strings.Contains(toJSON(m), "tenant.limit_invalid") {
		t.Fatalf("limites inválidos = %d %v", code, m)
	}
	if code, m := e.call("GET", "/api/v1/central/tenants?q=zeta", ""); code != 200 || m["total"].(float64) != 0 {
		t.Fatalf("a recusa não pode criar o tenant: %d %v", code, m)
	}
	code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"Zeta","slug":"zeta","adminEmails":["a@zeta.com"],"limits":{"maxCreated":5,"diskMb":1000}}`)
	if code != 201 {
		t.Fatalf("criar = %d %v", code, m)
	}
	id := m["tenant"].(map[string]any)["id"].(string)
	if code, m := e.call("GET", "/api/v1/central/tenants/"+id+"/limits", ""); code != 200 || m["limits"].(map[string]any)["maxCreated"].(float64) != 5 {
		t.Fatalf("limites gravados = %d %v", code, m)
	}
}
