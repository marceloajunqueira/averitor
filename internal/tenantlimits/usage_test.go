package tenantlimits

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/apps"
)

type fakeSource struct {
	ws      []apps.Workspace
	metrics map[string][4]int64 // workspaceID → mem, cpu, disk, (sem uso)
	apps    int
	calls   int
}

func (f *fakeSource) job(plat *Store) *UsageJob {
	return &UsageJob{
		Plat:       plat.DB,
		TenantOf:   func(ctx context.Context) string { return "t1" },
		Workspaces: func(context.Context, string) ([]apps.Workspace, error) { f.calls++; return f.ws, nil },
		Latest: func(_ context.Context, id string) (int64, int64, int64, string, error) {
			m := f.metrics[id]
			return m[0], m[1], m[2], "2026-10-27T10:00:00Z", nil
		},
		CountApps: func(context.Context, string) (int, error) { return f.apps, nil },
	}
}

func TestUsageJobAggregatesAllAppsDiskAndOnlyRunningMemory(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	f := &fakeSource{
		ws: []apps.Workspace{
			{ID: "w1", AppID: "a1", State: apps.StateRunning},
			{ID: "w2", AppID: "a2", State: apps.StateStopped},
			{ID: "w3", AppID: "a3", State: apps.StateStarting},
		},
		// o app parado tem a última amostra de quando rodou: memória e CPU dele não contam, o disco sim
		metrics: map[string][4]int64{"w1": {1000, 300, 5000, 0}, "w2": {900, 200, 7000, 0}, "w3": {0, 0, 0, 0}},
		apps:    3,
	}
	job := f.job(s)
	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var mem, cpu, disk, running, created int64
	var at string
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT mem_bytes, cpu_millis, disk_bytes, running, created, measured_at FROM tenant_usage WHERE tenant_id = 't1'`).
		Scan(&mem, &cpu, &disk, &running, &created, &at); err != nil {
		t.Fatal(err)
	}
	if mem != 1000 || cpu != 300 || disk != 12000 || running != 2 || created != 3 || at == "" {
		t.Fatalf("uso = mem %d cpu %d disk %d running %d created %d at %q", mem, cpu, disk, running, created, at)
	}
	// idempotente: rodar de novo regrava a mesma linha
	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_usage`).Scan(&n)
	if n != 1 {
		t.Fatalf("linhas = %d", n)
	}
}

func TestUsageJobWritesZerosForATenantWithoutApps(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	job := (&fakeSource{}).job(s)
	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var disk, created int64
	var at string
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT disk_bytes, created, measured_at FROM tenant_usage WHERE tenant_id = 't1'`).Scan(&disk, &created, &at); err != nil {
		t.Fatal(err)
	}
	if disk != 0 || created != 0 || at == "" {
		t.Fatalf("zeros: %d %d %q", disk, created, at)
	}
}

func TestUsageJobSkipsAContextWithoutTenant(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	f := &fakeSource{}
	job := f.job(s)
	job.TenantOf = func(context.Context) string { return "" }
	if err := job.Run(ctx); err != nil || f.calls != 0 {
		t.Fatalf("sem tenant no contexto não faz nada: %v, %d chamadas", err, f.calls)
	}
}
