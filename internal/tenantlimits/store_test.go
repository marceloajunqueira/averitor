package tenantlimits

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/platformdb"
)

func newStore(t *testing.T) (*Store, func(q string, args ...any)) {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := plat.Write.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO workspace_hosts (id, kind, name, created_at, updated_at) VALUES ('local', 'local', 'Local', 't', 't')`)
	return &Store{DB: plat}, exec
}

func place(exec func(string, ...any), tenant, app string, mem, cpu int64, running bool, pending bool, state string) {
	r := 0
	if running {
		r = 1
	}
	var pend any
	if pending {
		pend = "2026-10-27T10:00:00Z"
	}
	exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, cpu_millis, running, pending_since, state, placed_at, updated_at) VALUES (?, ?, 'local', ?, ?, ?, ?, ?, 't', 't')`,
		tenant, app, mem, cpu, r, pend, state)
}

func TestPutValidatesAndEmptyLimitsRemoveTheRow(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	if err := s.Put(ctx, "t1", Limits{MemoryMB: p(0)}, "ana"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("0 deveria ser inválido: %v", err)
	}
	if err := s.Put(ctx, "t1", Limits{MemoryMB: p(2048), MaxRunning: p(3)}, "ana"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "t1")
	if err != nil || got.MemoryMB == nil || *got.MemoryMB != 2048 || got.MaxRunning == nil || *got.MaxRunning != 3 || got.CPUMillis != nil {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if err := s.Put(ctx, "t1", Limits{}, "ana"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_limits WHERE tenant_id = 't1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("todos nulos deveria remover a linha: n=%d %v", n, err)
	}
	if got, err := s.Get(ctx, "nunca"); err != nil || !got.Empty() {
		t.Fatalf("sem linha = sem limites: %+v %v", got, err)
	}
}

func TestViewJoinsLimitsUsageAndReservations(t *testing.T) {
	ctx := context.Background()
	s, exec := newStore(t)
	exec(`INSERT INTO tenant_usage (tenant_id, mem_bytes, cpu_millis, disk_bytes, running, created, measured_at) VALUES ('t1', 500, 300, ?, 2, 4, '2026-10-27T10:00:00Z')`, 900*mib)
	place(exec, "t1", "a1", 1024*mib, 1000, true, false, "placed")  // ligado
	place(exec, "t1", "a2", 1024*mib, 1000, false, true, "placed")  // reserva pendente
	place(exec, "t1", "a3", 4096*mib, 2000, false, false, "placed") // desligado: não conta
	place(exec, "t1", "a4", 4096*mib, 2000, true, false, "moving")  // em movimentação: não conta
	place(exec, "t2", "b1", 1024*mib, 1000, true, false, "placed")  // outro tenant
	if err := s.Put(ctx, "t1", Limits{MemoryMB: p(2048), CPUMillis: p(4000), DiskMB: p(1000), MaxRunning: p(4), MaxCreated: p(4)}, "ana"); err != nil {
		t.Fatal(err)
	}
	v, err := s.View(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Memory.Used != 2048*mib || v.Memory.Band != 100 || v.CPU.Used != 2000 || v.CPU.Band != 0 || v.Running.Used != 2 || v.Running.Band != 0 {
		t.Fatalf("reservado: %+v", v)
	}
	if v.Disk.Used != 900*mib || v.Disk.Band != 80 || v.Created.Used != 4 || v.Created.Band != 100 {
		t.Fatalf("medido: %+v", v)
	}
	if v.Memory.Limit == nil || *v.Memory.Limit != 2048*mib || v.Memory.Available == nil || *v.Memory.Available != 0 {
		t.Fatalf("limite e disponível de memória: %+v", v.Memory)
	}
	if v.Real.MemBytes != 500 || v.Real.CPUMillis != 300 || v.MeasuredAt == "" || !v.HasLimits || !v.OverLimit {
		t.Fatalf("real/medição/acima: %+v", v)
	}
	// tenant sem limites e sem linha de uso: "medindo"
	v2, err := s.View(ctx, "t2")
	if err != nil || v2.HasLimits || v2.OverLimit || v2.MeasuredAt != "" || v2.Memory.Used != 1024*mib || v2.Memory.Limit != nil || v2.Memory.Band != 0 {
		t.Fatalf("t2 = %+v, %v", v2, err)
	}
}

func TestViewsReturnsEveryTenantInOnePass(t *testing.T) {
	ctx := context.Background()
	s, exec := newStore(t)
	for _, id := range []string{"t1", "t2", "t3"} {
		exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes, created, measured_at) VALUES (?, 10, 1, 't')`, id)
	}
	place(exec, "t1", "a1", 100, 10, true, false, "placed")
	if err := s.Put(ctx, "t2", Limits{MaxRunning: p(1)}, "x"); err != nil {
		t.Fatal(err)
	}
	all, err := s.Views(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all["t1"].Memory.Used != 100 || !all["t2"].HasLimits || all["t3"].HasLimits {
		t.Fatalf("Views = %+v", all)
	}
}

func TestLoadTxReadsLimitsUsageAndReservationsExcludingTheApp(t *testing.T) {
	ctx := context.Background()
	s, exec := newStore(t)
	exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes, created, measured_at) VALUES ('t1', 77, 5, 't')`)
	place(exec, "t1", "a1", 100, 10, true, false, "placed")
	place(exec, "t1", "a2", 200, 20, true, false, "placed")
	if err := s.Put(ctx, "t1", Limits{MaxRunning: p(9)}, "x"); err != nil {
		t.Fatal(err)
	}
	l, u, err := LoadTx(ctx, s.DB.Read, "t1", "a2")
	if err != nil {
		t.Fatal(err)
	}
	if l.MaxRunning == nil || *l.MaxRunning != 9 || u.ReservedMemBytes != 100 || u.ReservedCPUMillis != 10 || u.Running != 1 || u.DiskBytes != 77 || u.Created != 5 {
		t.Fatalf("LoadTx = %+v %+v", l, u)
	}
	l, u, err = LoadTx(ctx, s.DB.Read, "sem-nada", "")
	if err != nil || !l.Empty() || u != (Usage{}) {
		t.Fatalf("tenant sem dados: %+v %+v %v", l, u, err)
	}
}
