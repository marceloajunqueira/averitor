package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

type movesEnv struct {
	h      http.Handler
	sess   string
	store  *wshosts.Store
	svc    *wshosts.TenantMoveService
	a, b   *wshosts.Host
	fa, fb *wshoststest.Fake
	plat   *db.DB
	pool   *db.Pool
	// overcommits são os avisos de sobrealocação que o PUT dos limites disparou.
	overcommits []tenantlimits.Overcommit
}

type stubMoveEnv struct{ plat *db.DB }

func (s stubMoveEnv) StopTenantEnvs(ctx context.Context, tenantID string) error {
	_, err := s.plat.Write.ExecContext(ctx, `UPDATE host_placements SET running = 0, pending_since = NULL WHERE tenant_id = ?`, tenantID)
	return err
}
func (stubMoveEnv) AppName(_ context.Context, _, appID string) string { return "app " + appID }

func newMovesEnv(t *testing.T) *movesEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 8})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(ctx)
	e := &movesEnv{store: store, plat: plat, pool: pool, fa: wshoststest.New(), fb: wshoststest.New()}
	rts := map[string]wshosts.HostRuntime{}
	router := &wshosts.Router{Store: store, Local: wshoststest.New(), Dial: func(h *wshosts.Host) (wshosts.HostRuntime, error) { return rts[h.Name], nil }}
	mk := func(name string, f *wshoststest.Fake) *wshosts.Host {
		h := &wshosts.Host{Name: name}
		if err := store.Create(ctx, h); err != nil {
			t.Fatal(err)
		}
		_ = store.SetState(ctx, h.ID, wshosts.StateAvailable)
		const g = int64(1) << 30
		_ = store.RecordStatus(ctx, h.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g})
		rts[name] = f
		return h
	}
	e.a, e.b = mk("a", e.fa), mk("b", e.fb)
	moves := &wshosts.MoveService{Store: store, Router: router, Ctx: ctx}
	e.svc = &wshosts.TenantMoveService{Store: store, Router: router, Env: stubMoveEnv{plat}, Moves: moves, PollEvery: 10 * time.Millisecond}
	go e.svc.Run(ctx)

	audit := &platform.Audit{DB: plat}
	tenants := &platform.Tenants{
		Plat: plat, Pool: pool, Domain: "exemplo.com", Audit: audit,
		Hosts:   platform.NewHostIndex(plat, "central.acme.com"),
		Slugs:   &platform.Slugs{DB: plat, CentralHost: "central.acme.com"},
		Invites: &platform.Invites{DB: plat},
		Users:   users.New(pool.DB()),
		Servers: wshosts.TenantHosts{Store: store},
		Guard: func(ctx context.Context, id string) error {
			if moving, _ := store.TenantMoving(ctx, id); moving {
				return platform.ErrTenantMoving
			}
			return nil
		},
	}
	lim := &tenantlimits.Store{DB: plat}
	ct := &CentralTenants{Tenants: tenants, Audit: audit, Moves: e.svc, Limits: lim}
	cl := &CentralLimits{Limits: lim, Tenants: tenants, Overcommit: func(_ *http.Request, o tenantlimits.Overcommit) { e.overcommits = append(e.overcommits, o) }}
	cm := &CentralMoves{Moves: e.svc, Tenants: tenants}
	cv := &CentralVolumeLimits{Limits: pubbackup.PlatformLimits{DB: plat}, Tenants: tenants, TenantDB: pool.DBFor}
	hosts := &HostsAPI{PerTenant: true}
	ops := &CentralOpsAPI{Hosts: &wshosts.Service{Store: store, Router: router}, Limits: lim, Tenants: tenants}
	idp := &fakeIDP{id: auth.Identity{Email: "ana@acme.com", EmailVerified: true}}
	h, _ := newCentralOn(t, plat, idp, true, []func(*http.ServeMux, func(http.Handler) http.Handler){ct.Mount, cm.Mount, cl.Mount, ops.Mount, hosts.Mount, cv.Mount})
	e.h, e.sess = h, centralLogin(t, h, "ana@acme.com")
	return e
}

func (e *movesEnv) call(method, path, body string) (int, map[string]any) {
	rr := centralDo(e.h, method, path, e.sess, body)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m
}

func (e *movesEnv) createTenant(t *testing.T, slug, host string) string {
	t.Helper()
	code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"`+slug+`","slug":"`+slug+`","adminEmails":["a@`+slug+`.com"],"hostId":"`+host+`"}`)
	if code != 201 {
		t.Fatalf("criar = %d %v", code, m)
	}
	return m["tenant"].(map[string]any)["id"].(string)
}

func (e *movesEnv) waitState(t *testing.T, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if code, m := e.call("GET", "/api/v1/central/tenants/"+id+"/move", ""); code == 200 && m["state"] == want {
			return m
		}
		time.Sleep(15 * time.Millisecond)
	}
	code, m := e.call("GET", "/api/v1/central/tenants/"+id+"/move", "")
	t.Fatalf("a movimentação não chegou a %s: %d %v", want, code, m)
	return nil
}

func TestCentralTenantMoveOverHTTP(t *testing.T) {
	e := newMovesEnv(t)
	if code, m := e.call("POST", "/api/v1/central/tenants", `{"name":"x","slug":"xxxx","adminEmails":["a@x.com"],"hostId":"nao-existe"}`); code != 400 || !strings.Contains(toJSON(m), "tenant.host_invalid") {
		t.Fatalf("servidor inválido = %d %v", code, m)
	}
	id := e.createTenant(t, "acme", e.a.ID)
	if code, m := e.call("GET", "/api/v1/central/tenants/"+id, ""); code != 200 || m["tenant"].(map[string]any)["hostId"] != e.a.ID || m["tenant"].(map[string]any)["hostName"] != "a" {
		t.Fatalf("detalhe = %d %v", code, m)
	}
	const g = int64(1) << 30
	if _, err := e.plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES (?, 'app0001', ?, ?, ?, 0, 'x', 'x')`, id, e.a.ID, g, 5*g); err != nil {
		t.Fatal(err)
	}
	e.fa.Data["app0001"] = make([]byte, 2048)

	code, pv := e.call("GET", "/api/v1/central/tenants/"+id+"/move/preview?to="+e.b.ID, "")
	if code != 200 || pv["ok"] != true || pv["apps"].(float64) != 1 {
		t.Fatalf("preview = %d %v", code, pv)
	}
	if code, m := e.call("GET", "/api/v1/central/tenants/"+id+"/move/preview?to="+e.a.ID, ""); code != 200 || m["ok"] != false || m["reason"] != "same_host" {
		t.Fatalf("mesmo servidor = %d %v", code, m)
	}
	if code, _ := e.call("GET", "/api/v1/central/tenants/"+id+"/move/preview?to=nao-existe", ""); code != 404 {
		t.Fatalf("destino inexistente = %d", code)
	}
	if code, _ := e.call("GET", "/api/v1/central/tenants/"+id+"/move", ""); code != 404 {
		t.Fatalf("sem movimentação = %d", code)
	}
	if code, _ := e.call("POST", "/api/v1/central/tenants/"+id+"/move", `{"to":"`+e.b.ID+`"}`); code != 400 {
		t.Fatalf("sem confirmação = %d", code)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/move", `{"to":"`+e.a.ID+`","confirm":true}`); code != 409 || !strings.Contains(toJSON(m), "tenant.move_refused") {
		t.Fatalf("recusa com motivo = %d %v", code, m)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/move", `{"to":"`+e.b.ID+`","confirm":true}`); code != 202 {
		t.Fatalf("mover = %d %v", code, m)
	}
	done := e.waitState(t, id, "awaiting_cleanup")
	if done["appsDone"].(float64) != 1 {
		t.Fatalf("estado final = %v", done)
	}
	code, m := e.call("GET", "/api/v1/central/tenants/"+id, "")
	if code != 200 || m["tenant"].(map[string]any)["hostId"] != e.b.ID || m["move"] == nil || len(m["moveHistory"].([]any)) != 1 || len(m["misplaced"].([]any)) != 0 {
		t.Fatalf("detalhe depois de mover = %d %v", code, m)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/move", `{"to":"`+e.a.ID+`","confirm":true}`); code != 409 || !strings.Contains(toJSON(m), "tenant.moving") {
		t.Fatalf("mover de novo = %d %v", code, m)
	}
	if code, _ := e.call("POST", "/api/v1/central/tenants/"+id+"/move/cancel", ""); code != 409 {
		t.Fatalf("nada a cancelar = %d", code)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/move/confirm-cleanup", ""); code != 200 || m["state"] != "done" {
		t.Fatalf("limpeza = %d %v", code, m)
	}
	if _, ok := e.fa.Data["app0001"]; ok {
		t.Fatal("a cópia antiga deveria ter sido apagada")
	}
	if code, _ := e.call("POST", "/api/v1/central/tenants/"+id+"/server", `{"to":"`+e.a.ID+`","confirm":"acme"}`); code != 409 {
		t.Fatalf("servidor vivo não é reatribuído = %d", code)
	}
	if code, m := e.call("GET", "/api/v1/central/moves", ""); code != 200 || len(m["items"].([]any)) != 0 {
		t.Fatalf("fila = %d %v", code, m)
	}
}

func TestCentralSuspendAndRemoveAreRefusedWhileTheTenantIsQueuedToMove(t *testing.T) {
	e := newMovesEnv(t)
	id := e.createTenant(t, "acme", e.a.ID)
	gate := make(chan struct{})
	e.fa.BlockExport = gate
	const g = int64(1) << 30
	if _, err := e.plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES (?, 'app0001', ?, ?, ?, 0, 'x', 'x')`, id, e.a.ID, g, 5*g); err != nil {
		t.Fatal(err)
	}
	e.fa.Data["app0001"] = make([]byte, 2048)
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/move", `{"to":"`+e.b.ID+`","confirm":true}`); code != 202 {
		t.Fatalf("mover = %d %v", code, m)
	}
	e.waitState(t, id, "copying")
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/suspend", `{"reason":"teste"}`); code != 409 || !strings.Contains(toJSON(m), "tenant.moving") {
		t.Fatalf("suspender = %d %v", code, m)
	}
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/remove", `{"confirm":"acme","reason":"teste"}`); code != 409 || !strings.Contains(toJSON(m), "tenant.moving") {
		t.Fatalf("remover = %d %v", code, m)
	}
	if code, m := e.call("GET", "/api/v1/central/moves", ""); code != 200 || len(m["items"].([]any)) != 1 {
		t.Fatalf("fila = %d %v", code, m)
	}
	if code, m := e.call("GET", "/api/v1/central/tenants", ""); code != 200 || m["items"].([]any)[0].(map[string]any)["move"] == nil {
		t.Fatalf("a lista deveria trazer a movimentação ativa: %d %v", code, m)
	}
	if code, _ := e.call("POST", "/api/v1/central/tenants/"+id+"/move/cancel", ""); code != 200 {
		t.Fatalf("cancelar = %d", code)
	}
	e.waitState(t, id, "canceled")
	close(gate)
	if code, m := e.call("POST", "/api/v1/central/tenants/"+id+"/suspend", `{"reason":"teste"}`); code != 202 {
		t.Fatalf("depois de cancelar volta a valer = %d %v", code, m)
	}
}

func TestPerEnvironmentHostRoutesAnswerPerTenantOnlyInMultiTenant(t *testing.T) {
	e := newMovesEnv(t)
	for _, c := range [][2]string{
		{"POST", "/api/v1/platform/environments/app1/move"},
		{"GET", "/api/v1/platform/tenants/t1/hosts"},
		{"PUT", "/api/v1/platform/tenants/t1/hosts"},
	} {
		if code, m := e.call(c[0], c[1], `{}`); code != 409 || !strings.Contains(toJSON(m), "host.per_tenant_only") {
			t.Fatalf("%s %s = %d %v", c[0], c[1], code, m)
		}
	}
}

// tenantDB devolve o banco de um tenant (para semear dados no teste).
func (e *movesEnv) tenantDB(id string) *db.DB { return e.pool.DBFor(id) }
