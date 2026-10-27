package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/recipes"
)

type opsEnv struct {
	h       http.Handler
	sess    string
	api     *PlatformOpsAPI
	pool    *db.Pool
	apps    map[string]string // nome do app → id
	stopped []string
	notices []string
	now     time.Time
}

func newOpsEnv(t *testing.T) *opsEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 4})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	e := &opsEnv{pool: pool, apps: map[string]string{}, now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}

	var tenants []PlatformTenant
	for _, c := range []struct {
		id, slug string
		apps     []string
		mem      []int64
	}{
		{"t-acme", "acme", []string{"orcamento", "estoque"}, []int64{300 << 20, 900 << 20}},
		{"t-beta", "beta", []string{"vendas"}, []int64{600 << 20}},
	} {
		d := pool.DBFor(c.id)
		if err := pool.Migrate(ctx, c.id); err != nil {
			t.Fatal(err)
		}
		tctx := orgctx.With(ctx, c.id)
		if err := orgctx.EnsureWithID(tctx, d, c.id, c.slug); err != nil {
			t.Fatal(err)
		}
		tenants = append(tenants, PlatformTenant{ID: c.id, Slug: c.slug, Name: "Empresa " + c.slug, State: "active"})
		for i, name := range c.apps {
			seed := dbtest.SeedApp(t, d, c.id, name)
			e.apps[name] = seed.App
			repo := apps.NewRepo(d)
			ws := &apps.Workspace{OrgID: c.id, AppID: seed.App, DataPath: "/data/workspaces/" + seed.App, State: apps.StateStopped}
			if err := repo.CreateWorkspace(tctx, ws); err != nil {
				t.Fatal(err)
			}
			if err := repo.SetWorkspaceRuntime(tctx, ws.ID, apps.StateRunning, "c", "n"); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Write.ExecContext(tctx, `INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES (?, 'workspace', ?, ?, ?, ?)`,
				db.Now(), ws.ID, c.mem[i], int64(100*(i+1)), int64(50<<20)*int64(i+1)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// um ambiente parado de outro app não aparece na lista
	d := pool.DBFor("t-beta")
	tctx := orgctx.With(ctx, "t-beta")
	seed := dbtest.SeedApp(t, d, "t-beta", "parado")
	if err := apps.NewRepo(d).CreateWorkspace(tctx, &apps.Workspace{OrgID: "t-beta", AppID: seed.App, DataPath: "/x", State: apps.StateStopped}); err != nil {
		t.Fatal(err)
	}

	e.api = &PlatformOpsAPI{
		DB: pool.DB(), Apps: apps.NewRepo(pool.DB()), Areas: areas.NewRepo(pool.DB()), Recipes: recipes.NewRepo(pool.DB()),
		Tenants: func(context.Context) ([]PlatformTenant, error) { return tenants, nil },
		Stop: func(_ context.Context, tenantID, appID, reason string) error {
			if appID == "falha" {
				return errors.New("docker fora do ar")
			}
			e.stopped = append(e.stopped, tenantID+"/"+appID+"/"+reason)
			return nil
		},
		Notify: func(_ context.Context, tenantID, app, reason string) {
			e.notices = append(e.notices, tenantID+"/"+app+"/"+reason)
		},
		Audit:          &platform.Audit{DB: plat},
		ProtectPercent: 90,
		HostMemory:     func() (uint64, uint64, error) { return 16 << 30, 1 << 30, nil }, // 93,75% usado
		HostCPU:        func() (float64, int, error) { return 42.5, 8, nil },
		HostDisk:       func() (uint64, uint64, error) { return 100 << 30, 40 << 30, nil },
		Now:            func() time.Time { return e.now },
	}
	idp := &fakeIDP{}
	idp.id.Email, idp.id.EmailVerified = "ana@acme.com", true
	h, _ := newCentralOn(t, plat, idp, true, []func(*http.ServeMux, func(http.Handler) http.Handler){e.api.Mount})
	e.h, e.sess = h, centralLogin(t, h, "ana@acme.com")
	return e
}

func (e *opsEnv) get(path string) (int, map[string]any) {
	rr := centralDo(e.h, "GET", path, e.sess, "")
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func itemNames(m map[string]any) []string {
	var out []string
	for _, it := range m["items"].([]any) {
		out = append(out, it.(map[string]any)["appName"].(string))
	}
	return out
}

func TestPlatformServerShowsTheHostAndTheProtectionThreshold(t *testing.T) {
	e := newOpsEnv(t)
	code, m := e.get("/api/v1/platform/server")
	if code != 200 || m["memPercent"].(float64) != 93 || m["diskPercent"].(float64) != 40 || m["hostCpus"].(float64) != 8 ||
		m["protectPercent"].(float64) != 90 || m["protecting"] != true {
		t.Fatalf("servidor = %d %v", code, m)
	}
	e.api.HostMemory = func() (uint64, uint64, error) { return 16 << 30, 12 << 30, nil }
	if _, m = e.get("/api/v1/platform/server"); m["protecting"] != false {
		t.Errorf("abaixo do limiar não protege: %v", m)
	}
}

func TestPlatformEnvironmentsListEveryTenantWithFilterAndSort(t *testing.T) {
	e := newOpsEnv(t)
	code, m := e.get("/api/v1/platform/environments")
	if code != 200 || m["total"].(float64) != 3 {
		t.Fatalf("lista = %d %v", code, m)
	}
	for _, n := range itemNames(m) {
		if n == "parado" {
			t.Error("ambiente parado não entra na lista")
		}
	}
	if _, m = e.get("/api/v1/platform/environments?sort=mem&order=desc"); strings.Join(itemNames(m), ",") != "estoque,vendas,orcamento" {
		t.Errorf("por memória = %v", itemNames(m))
	}
	if _, m = e.get("/api/v1/platform/environments?sort=mem&order=asc"); strings.Join(itemNames(m), ",") != "orcamento,vendas,estoque" {
		t.Errorf("por memória crescente = %v", itemNames(m))
	}
	if _, m = e.get("/api/v1/platform/environments?sort=disk"); itemNames(m)[0] != "estoque" {
		t.Errorf("por disco = %v", itemNames(m))
	}
	if _, m = e.get("/api/v1/platform/environments?sort=cpu"); itemNames(m)[0] != "estoque" {
		t.Errorf("por CPU = %v", itemNames(m))
	}
	if _, m = e.get("/api/v1/platform/environments?tenant=beta"); strings.Join(itemNames(m), ",") != "vendas" {
		t.Errorf("filtro por slug = %v", itemNames(m))
	}
	if _, m = e.get("/api/v1/platform/environments?tenant=t-acme&sort=tenant"); len(itemNames(m)) != 2 {
		t.Errorf("filtro por id = %v", itemNames(m))
	}
	first := m["items"].([]any)[0].(map[string]any)
	if first["memLimitBytes"].(float64) <= 0 || first["tenantSlug"] != "acme" || first["state"] != "running" {
		t.Errorf("linha = %v", first)
	}
	if code, _ := e.get("/api/v1/platform/environments?tenant=nao-existe"); code != 200 {
		t.Errorf("tenant sem ambientes = %d", code)
	}
	// sem sessão da central, nada
	if rr := centralDo(e.h, "GET", "/api/v1/platform/environments", "", ""); rr.Code != 401 {
		t.Errorf("sem sessão = %d", rr.Code)
	}
}

func TestPlatformEnvironmentsAreCachedForFiveSeconds(t *testing.T) {
	e := newOpsEnv(t)
	calls := 0
	list := e.api.Tenants
	e.api.Tenants = func(c context.Context) ([]PlatformTenant, error) { calls++; return list(c) }
	e.get("/api/v1/platform/environments")
	e.get("/api/v1/platform/environments?sort=mem")
	if calls != 1 {
		t.Errorf("dentro de 5 s a consulta se repete: %d", calls)
	}
	e.now = e.now.Add(6 * time.Second)
	e.get("/api/v1/platform/environments")
	if calls != 2 {
		t.Errorf("depois de 5 s deveria reconsultar: %d", calls)
	}
}

func TestPlatformStopRequiresAReasonAndNotifiesAndAuditsBothSides(t *testing.T) {
	e := newOpsEnv(t)
	post := func(app, body string) int {
		return centralDo(e.h, "POST", "/api/v1/platform/environments/"+app+"/stop", e.sess, body).Code
	}
	if c := post(e.apps["vendas"], `{"reason":"  "}`); c != 400 {
		t.Errorf("sem motivo = %d", c)
	}
	if c := post("nao-existe", `{"reason":"abuso"}`); c != 404 {
		t.Errorf("app inexistente = %d", c)
	}
	if c := post(e.apps["vendas"], `{"reason":"consumo anormal de CPU"}`); c != 202 {
		t.Fatalf("desligar = %d", c)
	}
	if len(e.stopped) != 1 || e.stopped[0] != "t-beta/"+e.apps["vendas"]+"/consumo anormal de CPU" {
		t.Errorf("desligamento = %v", e.stopped)
	}
	if len(e.notices) != 1 || e.notices[0] != "t-beta/vendas/consumo anormal de CPU" {
		t.Errorf("aviso ao admin do tenant = %v", e.notices)
	}
	rows, err := e.api.Audit.List(context.Background(), platform.AuditQuery{TenantID: "t-beta", Action: "environment.stop"})
	if err != nil || len(rows) != 1 || rows[0].Actor != "ana@acme.com" || rows[0].Reason != "consumo anormal de CPU" {
		t.Errorf("auditoria da central = %+v %v", rows, err)
	}
	// o cache é invalidado: a lista seguinte é consultada de novo
	calls := 0
	list := e.api.Tenants
	e.api.Tenants = func(c context.Context) ([]PlatformTenant, error) { calls++; return list(c) }
	e.get("/api/v1/platform/environments")
	if calls != 1 {
		t.Errorf("depois de desligar a lista deve ser relida: %d", calls)
	}
	if c := centralDo(e.h, "POST", "/api/v1/platform/environments/x/stop", "", `{"reason":"x"}`).Code; c != 401 {
		t.Errorf("sem sessão = %d", c)
	}
}

func TestPlatformEnvironmentsCarryTheServerAndFilterByIt(t *testing.T) {
	e := newOpsEnv(t)
	all := itemNamesOf(t, e, "/api/v1/platform/environments")
	if len(all) < 2 {
		t.Fatalf("o cenário deveria ter ambientes ligados: %v", all)
	}
	first := e.apps[all[0]]
	e.api.Placements = func(context.Context) (map[string][2]string, error) {
		return map[string][2]string{first: {"h1", "vps-1"}}, nil
	}
	e.api.invalidate()
	code, m := e.get("/api/v1/platform/environments")
	if code != 200 {
		t.Fatalf("lista = %d %v", code, m)
	}
	var withHost int
	for _, it := range m["items"].([]any) {
		row := it.(map[string]any)
		if row["hostId"] == "h1" && row["hostName"] == "vps-1" && row["appId"] == first {
			withHost++
		}
	}
	if withHost != 1 {
		t.Fatalf("só o ambiente colocado traz o servidor: %v", m)
	}
	_, m = e.get("/api/v1/platform/environments?host=h1")
	if items := m["items"].([]any); len(items) != 1 || items[0].(map[string]any)["appId"] != first {
		t.Fatalf("filtro por servidor: %v", m)
	}
}

func itemNamesOf(t *testing.T, e *opsEnv, path string) []string {
	t.Helper()
	code, m := e.get(path)
	if code != 200 {
		t.Fatalf("%s = %d %v", path, code, m)
	}
	return itemNames(m)
}
