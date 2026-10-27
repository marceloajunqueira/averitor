package tenantlimits

import (
	"context"
	"testing"
)

type sent struct {
	kind, limit string
	band        int
}

func TestAlertsJobAlertsOncePerBandAndRearmsWhenTheUseDrops(t *testing.T) {
	s, exec := newStore(t)
	ctx := context.Background()
	exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1', 'acme', 'Acme', 'active', 't')`)
	if err := s.Put(ctx, "t1", Limits{MaxRunning: i64(10)}, "ana"); err != nil {
		t.Fatal(err)
	}
	var tenant, platform []sent
	j := &AlertsJob{
		Store: s, TenantOf: func(context.Context) string { return "t1" },
		TenantAlert: func(_ context.Context, _, kind, limit string, band int) error {
			tenant = append(tenant, sent{kind, limit, band})
			return nil
		},
		PlatformAlert: func(_ context.Context, _, limit string, band int) error {
			platform = append(platform, sent{"", limit, band})
			return nil
		},
	}
	setRunning := func(n int) {
		exec(`DELETE FROM host_placements`)
		for i := 0; i < n; i++ {
			place(exec, "t1", "app"+string(rune('a'+i)), 1, 0, true, false, "placed")
		}
	}
	run := func() {
		t.Helper()
		if err := j.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}

	setRunning(7)
	run()
	if len(tenant) != 0 {
		t.Fatalf("70%% não alerta: %+v", tenant)
	}
	setRunning(8)
	run()
	run() // sem mudar de faixa não repete
	if len(tenant) != 1 || tenant[0] != (sent{KindTenantLimit80, "running", 80}) || len(platform) != 1 || platform[0].band != 80 {
		t.Fatalf("80%%: tenant=%+v platform=%+v", tenant, platform)
	}
	setRunning(10)
	run()
	if len(tenant) != 2 || tenant[1] != (sent{KindTenantLimit100, "running", 100}) || platform[1].band != 100 {
		t.Fatalf("100%%: tenant=%+v platform=%+v", tenant, platform)
	}
	setRunning(5) // cai e rearma
	run()
	setRunning(8)
	run()
	if len(tenant) != 3 || tenant[2].band != 80 {
		t.Fatalf("depois de cair, subir de novo alerta: %+v", tenant)
	}
	var band int
	_ = s.DB.Read.QueryRow(`SELECT band FROM tenant_limit_state WHERE tenant_id = 't1' AND "limit" = 'running'`).Scan(&band)
	if band != 80 {
		t.Fatalf("faixa guardada = %d", band)
	}
}

func TestAlertsJobAJumpStraightTo100OnlyAlertsAt100(t *testing.T) {
	s, exec := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, "t1", Limits{MaxRunning: i64(2)}, "ana"); err != nil {
		t.Fatal(err)
	}
	place(exec, "t1", "a1", 1, 0, true, false, "placed")
	place(exec, "t1", "a2", 1, 0, true, false, "placed")
	var tenant []sent
	j := &AlertsJob{Store: s, TenantOf: func(context.Context) string { return "t1" },
		TenantAlert: func(_ context.Context, _, kind, limit string, band int) error {
			tenant = append(tenant, sent{kind, limit, band})
			return nil
		}}
	if err := j.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(tenant) != 1 || tenant[0].kind != KindTenantLimit100 {
		t.Fatalf("alertas = %+v", tenant)
	}
}

func TestOvercommitWarnsWhenTheQuotasOfAServersTenantsExceedItsCapacity(t *testing.T) {
	s, exec := newStore(t)
	ctx := context.Background()
	const g = int64(1) << 30
	exec(`UPDATE workspace_hosts SET mem_total = ?, mem_limit_pct = 90 WHERE id = 'local'`, 10*g)
	exec(`INSERT INTO tenants (id, slug, name, state, created_at, host_id) VALUES ('t1', 'a', 'A', 'active', 't', 'local'), ('t2', 'b', 'B', 'active', 't', NULL)`)
	_ = s.Put(ctx, "t1", Limits{MemoryMB: i64(5 * 1024)}, "ana")
	if o, err := s.OvercommitOf(ctx, "local"); err != nil || o != nil {
		t.Fatalf("5 GiB cabem em 9 GiB: %+v %v", o, err)
	}
	_ = s.Put(ctx, "t2", Limits{MemoryMB: i64(5 * 1024)}, "ana") // host_id nulo é o servidor local
	o, err := s.OvercommitOf(ctx, "local")
	if err != nil || o == nil || o.CommittedBytes != 10*g || o.CapacityBytes != 9*g {
		t.Fatalf("10 GiB passam de 9 GiB: %+v %v", o, err)
	}
	var got []Overcommit
	job := &OvercommitJob{Store: s, Alert: func(_ context.Context, o Overcommit) error { got = append(got, o); return nil }}
	if err := job.Run(ctx); err != nil || len(got) != 1 || got[0].HostID != "local" {
		t.Fatalf("job = %+v %v", got, err)
	}
}
