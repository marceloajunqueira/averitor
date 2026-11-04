package api

import (
	"context"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/pubbackup"
)

func TestCentralVolumeLimitsDefaultTenantAndAppExceptions(t *testing.T) {
	e := newMovesEnv(t)
	id := e.createTenant(t, "acme", "local")
	other := e.createTenant(t, "beta", "local")

	code, m := e.call("GET", "/api/v1/central/volume-limits", "")
	if code != 200 || m["defaultBytes"].(float64) != 5<<30 || len(m["tenants"].([]any)) != 2 {
		t.Fatalf("GET = %d %v", code, m)
	}
	row := m["tenants"].([]any)[0].(map[string]any)
	if row["limitBytes"] != nil || row["usedBytes"].(float64) != 0 || row["slug"] != "acme" {
		t.Fatalf("linha do tenant = %v", row)
	}

	// padrão global e contato
	if code, m := e.call("PUT", "/api/v1/central/volume-limits/default", `{"bytes":10737418240,"contact":"peça aumento à central"}`); code != 200 || m["defaultBytes"].(float64) != 10<<30 || m["contact"] != "peça aumento à central" {
		t.Fatalf("PUT default = %d %v", code, m)
	}
	for _, bad := range []string{`{"bytes":1048576}`, `{"bytes":3298534883328}`, `{"bytes":1073741824,"contact":"` + strings.Repeat("x", 201) + `"}`} {
		if code, m := e.call("PUT", "/api/v1/central/volume-limits/default", bad); code != 400 || !strings.Contains(toJSON(m), "volume_limit.invalid") {
			t.Fatalf("%.40s = %d %v", bad, code, m)
		}
	}

	// exceção do tenant: grava, vale no limite efetivo e pode ser removida
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/volume-limit", `{"bytes":21474836480}`); code != 204 {
		t.Fatalf("PUT tenant = %d", code)
	}
	_, m = e.call("GET", "/api/v1/central/volume-limits", "")
	acme := m["tenants"].([]any)[0].(map[string]any)
	if acme["limitBytes"].(float64) != 20<<30 {
		t.Fatalf("exceção = %v", m)
	}
	lim := pubbackup.PlatformLimits{DB: e.plat}
	if tl, _ := lim.TenantLimit(context.Background(), id); tl == nil || *tl != 20<<30 {
		t.Fatal("o limite do tenant deveria valer para o serviço de backup")
	}
	if tl, _ := lim.TenantLimit(context.Background(), other); tl != nil {
		t.Fatal("a exceção não pode vazar para outro tenant")
	}
	if code, m := e.call("PUT", "/api/v1/central/tenants/"+id+"/volume-limit", `{"bytes":1}`); code != 400 || !strings.Contains(toJSON(m), "volume_limit.invalid") {
		t.Fatalf("exceção inválida = %d %v", code, m)
	}
	if code, _ := e.call("PUT", "/api/v1/central/tenants/nao-existe/volume-limit", `{"bytes":2147483648}`); code != 404 {
		t.Fatalf("tenant inexistente = %d", code)
	}
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/volume-limit", `{"bytes":null}`); code != 204 {
		t.Fatalf("remover = %d", code)
	}
	if tl, _ := lim.TenantLimit(context.Background(), id); tl != nil {
		t.Fatal("a exceção deveria ter sido removida")
	}

	// exceção por app: gravada no banco do tenant; o app precisa existir nele
	tdb := e.tenantDB(id)
	seed := dbtest.SeedApp(t, tdb, dbtest.SeedOrg(t, tdb), "orcamento")
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/apps/"+seed.App+"/volume-limit", `{"bytes":32212254720}`); code != 204 {
		t.Fatalf("PUT app = %d", code)
	}
	repo := &pubbackup.Repo{DB: tdb}
	if s, _ := repo.Settings(db.WithTenant(context.Background(), id), seed.App); s.LimitBytes == nil || *s.LimitBytes != 30<<30 {
		t.Fatalf("exceção do app = %+v", s)
	}
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/apps/naoexiste/volume-limit", `{"bytes":2147483648}`); code != 404 {
		t.Fatalf("app inexistente = %d", code)
	}
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/apps/"+seed.App+"/volume-limit", `{"bytes":1}`); code != 400 {
		t.Fatalf("app com valor inválido = %d", code)
	}
	if code, _ := e.call("PUT", "/api/v1/central/tenants/"+id+"/apps/"+seed.App+"/volume-limit", `{"bytes":null}`); code != 204 {
		t.Fatalf("remover exceção do app = %d", code)
	}

	// auditado na central, com valor antigo e novo
	if code, m := e.call("GET", "/api/v1/central/audit?action=volume_limit.set", ""); code != 200 || !strings.Contains(toJSON(m), "volume_limit.set") {
		t.Fatalf("auditoria = %d %v", code, m)
	}
}
