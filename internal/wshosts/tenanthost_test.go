package wshosts

import (
	"context"
	"errors"
	"testing"
)

func TestTenantHostsSuggestPicksTheServerWithMostRoomAndIgnoresALoneLocal(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.EnsureLocal(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordStatus(ctx, LocalID, StatusInfo{APIVersion: APIVersion, MemTotal: 16 * gib, MemAvailable: 16 * gib, DiskTotal: 200 * gib, DiskFree: 200 * gib}); err != nil {
		t.Fatal(err)
	}
	th := TenantHosts{Store: s}
	if id, err := th.Suggest(ctx); err != nil || id != "" {
		t.Fatalf("só o local: %q %v", id, err)
	}
	a := addHost(t, s, "vps-a", 16, 200)
	b := addHost(t, s, "vps-b", 64, 800)
	if id, err := th.Suggest(ctx); err != nil || id != b.ID {
		t.Fatalf("deveria sugerir o de mais folga: %q %v", id, err)
	}
	addTenant(t, s, "t1", b.ID)
	if _, err := s.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES ('t1', 'app1', ?, ?, 0, 1, 'x', 'x')`, b.ID, 60*gib); err != nil {
		t.Fatal(err)
	}
	if id, _ := th.Suggest(ctx); id != a.ID && id != LocalID {
		t.Fatalf("com o b cheio a sugestão muda: %q", id)
	}

	if err := th.Valid(ctx, a.ID); err != nil {
		t.Fatalf("disponível: %v", err)
	}
	if err := th.Valid(ctx, LocalID); err != nil {
		t.Fatalf("local: %v", err)
	}
	_ = s.SetState(ctx, a.ID, StateDraining)
	if err := th.Valid(ctx, a.ID); err == nil {
		t.Fatal("esvaziando não recebe tenants novos")
	}
	if err := th.Valid(ctx, "inexistente"); err == nil {
		t.Fatal("servidor inexistente")
	}
}

func TestDeletingAServerThatHostsATenantIsRefusedAndTheViewListsTheTenants(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	_ = s.EnsureLocal(ctx)
	a := addHost(t, s, "vps-a", 16, 200)
	addTenant(t, s, "t1", a.ID)
	if err := s.Delete(ctx, a.ID); !errors.Is(err, ErrHasTenants) {
		t.Fatalf("Delete = %v", err)
	}
	list, err := s.TenantsOf(ctx, a.ID)
	if err != nil || len(list) != 1 || list[0].ID != "t1" || list[0].Apps != 0 {
		t.Fatalf("TenantsOf = %+v %v", list, err)
	}
	if _, err := s.DB.Write.Exec(`UPDATE tenants SET host_id = NULL`); err != nil {
		t.Fatal(err)
	}
	if local, _ := s.TenantsOf(ctx, LocalID); len(local) != 1 {
		t.Fatalf("host_id nulo é o servidor local: %+v", local)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatalf("sem tenants o servidor sai: %v", err)
	}
}
