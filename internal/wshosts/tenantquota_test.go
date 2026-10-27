package wshosts

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/averitor/averitor/internal/tenantlimits"
)

func i64(n int64) *int64 { return &n }

func setLimits(t *testing.T, s *Store, tenant string, l tenantlimits.Limits) {
	t.Helper()
	if err := (&tenantlimits.Store{DB: s.DB}).Put(context.Background(), tenant, l, "ana"); err != nil {
		t.Fatal(err)
	}
}

func limitOf(t *testing.T, err error) *tenantlimits.LimitError {
	t.Helper()
	var le *tenantlimits.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("esperava LimitError, veio %v", err)
	}
	return le
}

func TestQuotaRefusesByRunningMemoryCPUAndDisk(t *testing.T) {
	ctx := context.Background()
	p, _ := newPlacer(t)

	setLimits(t, p.Store, "t1", tenantlimits.Limits{MaxRunning: i64(1)})
	if _, err := p.Place(ctx, req("app00001")); err != nil {
		t.Fatal(err)
	}
	if le := limitOf(t, func() error { _, err := p.Place(ctx, req("app00002")); return err }()); le.Limit != "running" || le.Current != 1 || le.Max != 1 {
		t.Fatalf("running = %+v", le)
	}
	if err := p.Stopped(ctx, "app00001"); err != nil { // desligar libera a vaga
		t.Fatal(err)
	}
	if _, err := p.Place(ctx, req("app00002")); err != nil {
		t.Fatalf("depois de desligar um, outro liga: %v", err)
	}

	setLimits(t, p.Store, "t2", tenantlimits.Limits{MemoryMB: i64(3000)})
	r := func(app string) PlaceRequest { q := req(app); q.TenantID = "t2"; q.MemBytes = 2000 << 20; return q }
	if _, err := p.Place(ctx, r("app10001")); err != nil {
		t.Fatal(err)
	}
	if le := limitOf(t, func() error { _, err := p.Place(ctx, r("app10002")); return err }()); le.Limit != "memory" || le.Needs != 2000<<20 || le.Max != 3000<<20 {
		t.Fatalf("memory = %+v", le)
	}

	setLimits(t, p.Store, "t3", tenantlimits.Limits{CPUMillis: i64(1500)})
	c := func(app string) PlaceRequest { q := req(app); q.TenantID = "t3"; q.CPUMillis = 1000; return q }
	if _, err := p.Place(ctx, c("app20001")); err != nil {
		t.Fatal(err)
	}
	if le := limitOf(t, func() error { _, err := p.Place(ctx, c("app20002")); return err }()); le.Limit != "cpu" {
		t.Fatalf("cpu = %+v", le)
	}

	setLimits(t, p.Store, "t4", tenantlimits.Limits{DiskMB: i64(1000)})
	d := func(app string) PlaceRequest { q := req(app); q.TenantID = "t4"; return q }
	if _, err := p.Place(ctx, d("app30001")); err != nil { // disco é medido: abaixo do limite, liga
		t.Fatal(err)
	}
	if _, err := p.Store.DB.Write.Exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes) VALUES ('t4', ?)`, 1000<<20); err != nil {
		t.Fatal(err)
	}
	if le := limitOf(t, func() error { _, err := p.Place(ctx, d("app30002")); return err }()); le.Limit != "disk" {
		t.Fatalf("disk = %+v", le)
	}
}

func TestQuotaDoesNotCountTheSameAppTwiceAndIgnoresTenantsWithoutLimits(t *testing.T) {
	ctx := context.Background()
	p, _ := newPlacer(t)
	setLimits(t, p.Store, "t1", tenantlimits.Limits{MaxRunning: i64(1)})
	for i := 0; i < 3; i++ { // reservar de novo o mesmo app não gasta outra vaga
		if _, err := p.Place(ctx, req("app00001")); err != nil {
			t.Fatalf("tentativa %d: %v", i, err)
		}
	}
	other := req("app90001")
	other.TenantID = "sem-limite"
	for _, app := range []string{"app90001", "app90002", "app90003"} {
		other.AppID = app
		if _, err := p.Place(ctx, other); err != nil {
			t.Fatalf("sem limites nada muda: %v", err)
		}
	}
}

func TestQuotaLoweredBelowUsageStopsNothingButRefusesNewStarts(t *testing.T) {
	ctx := context.Background()
	p, _ := newPlacer(t)
	for _, app := range []string{"app00001", "app00002", "app00003"} {
		if _, err := p.Place(ctx, req(app)); err != nil {
			t.Fatal(err)
		}
	}
	setLimits(t, p.Store, "t1", tenantlimits.Limits{MaxRunning: i64(1)})
	var running int
	_ = p.Store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_placements WHERE tenant_id = 't1' AND pending_since IS NOT NULL`).Scan(&running)
	if running != 3 {
		t.Fatalf("a redução não pode desligar nada: %d", running)
	}
	limitOf(t, func() error { _, err := p.Place(ctx, req("app00004")); return err }())
}

func TestQuotaNeverLetsConcurrentRequestsPassTheLimit(t *testing.T) {
	ctx := context.Background()
	p, _ := newPlacer(t)
	setLimits(t, p.Store, "t1", tenantlimits.Limits{MaxRunning: i64(3)})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := p.Place(ctx, req("appc"+string(rune('a'+i))+"001"))
			mu.Lock()
			defer mu.Unlock()
			var le *tenantlimits.LimitError
			switch {
			case err == nil:
				ok++
			case errors.As(err, &le):
				refused++
			default:
				t.Errorf("erro inesperado: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 3 || refused != 17 {
		t.Fatalf("aceitos=%d recusados=%d (esperado 3 e 17)", ok, refused)
	}
}

func TestQuotaIsCheckedAfterMaintenanceAndBeforeSpendingServerCapacity(t *testing.T) {
	ctx := context.Background()
	p, a, _ := perTenant(t)
	addTenant(t, p.Store, "t1", a.ID)
	setLimits(t, p.Store, "t1", tenantlimits.Limits{MaxRunning: i64(0 + 1)})
	if _, err := p.Place(ctx, req("app00001")); err != nil {
		t.Fatal(err)
	}
	// manutenção primeiro: com a movimentação em fila, mesmo uma recusa de cota vira "em manutenção"
	addMove(t, p.Store, "m1", "t1", a.ID, LocalID, "queued")
	var moving *MovingError
	if _, err := p.Place(ctx, req("app00002")); !errors.As(err, &moving) {
		t.Fatalf("a manutenção vem antes da cota: %v", err)
	}
	// cota antes do servidor: o servidor do tenant está cheio, mas quem recusa é a cota (sem gastar capacidade nem alertar)
	_, _ = p.Store.DB.Write.Exec(`UPDATE tenant_moves SET state = 'done'`)
	var alerts int
	p.Alert = func(context.Context, string, string, string, map[string]any) { alerts++ }
	_ = p.Store.SetState(ctx, a.ID, StateDisabled)
	limitOf(t, func() error { _, err := p.Place(ctx, req("app00002")); return err }())
	if alerts != 0 {
		t.Fatalf("a recusa por cota não gera alerta de capacidade: %d", alerts)
	}
}
