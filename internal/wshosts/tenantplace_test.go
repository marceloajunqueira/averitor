package wshosts

import (
	"context"
	"errors"
	"testing"
)

func addTenant(t *testing.T, s *Store, id, hostID string) {
	t.Helper()
	var host any
	if hostID != "" {
		host = hostID
	}
	if _, err := s.DB.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at, host_id) VALUES (?, ?, ?, 'active', 't', ?)`, id, id+"slug", id, host); err != nil {
		t.Fatal(err)
	}
}

func addMove(t *testing.T, s *Store, id, tenant, from, to, state string) {
	t.Helper()
	if _, err := s.DB.Write.Exec(`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES (?, ?, ?, ?, ?, 't')`, id, tenant, from, to, state); err != nil {
		t.Fatal(err)
	}
}

func perTenant(t *testing.T) (*Placer, *Host, *Host) {
	t.Helper()
	p, _ := newPlacer(t)
	p.PerTenant = true
	a := addHost(t, p.Store, "vps-a", 16, 200)
	b := addHost(t, p.Store, "vps-b", 64, 800) // bem mais folga que a
	if err := p.Store.RecordStatus(context.Background(), LocalID, StatusInfo{APIVersion: APIVersion, MemTotal: 16 * gib, MemAvailable: 16 * gib, DiskTotal: 200 * gib, DiskFree: 200 * gib}); err != nil {
		t.Fatal(err)
	}
	return p, a, b
}

func TestPerTenantUsesOnlyTheTenantsServerEvenWhenAnotherHasMoreRoom(t *testing.T) {
	p, a, _ := perTenant(t)
	ctx := context.Background()
	addTenant(t, p.Store, "t1", a.ID)
	for _, app := range []string{"app00001", "app00002", "app00003"} {
		pl, err := p.Place(ctx, req(app))
		if err != nil || pl.HostID != a.ID {
			t.Fatalf("%s: %+v %v (esperado o servidor do tenant)", app, pl, err)
		}
	}
}

func TestPerTenantWithoutAServerMeansTheLocalOne(t *testing.T) {
	p, _, _ := perTenant(t)
	addTenant(t, p.Store, "t1", "") // host_id nulo
	pl, err := p.Place(context.Background(), req("app00001"))
	if err != nil || pl.HostID != LocalID {
		t.Fatalf("Place = %+v %v", pl, err)
	}
}

func TestPerTenantAcceptsADrainingServerButRefusesTheOthersWithTheirOwnReason(t *testing.T) {
	ctx := context.Background()
	p, a, _ := perTenant(t)
	addTenant(t, p.Store, "t1", a.ID)

	_ = p.Store.SetState(ctx, a.ID, StateDraining)
	if pl, err := p.Place(ctx, req("app00001")); err != nil || pl.HostID != a.ID {
		t.Fatalf("esvaziando continua servindo o tenant: %+v %v", pl, err)
	}

	_ = p.Store.SetState(ctx, a.ID, StateDisabled)
	var nc *NoCapacityError
	if _, err := p.Place(ctx, req("app00002")); !errors.As(err, &nc) {
		t.Fatalf("desativado deveria ser sem capacidade: %v", err)
	}

	_ = p.Store.SetState(ctx, a.ID, StateAvailable)
	if _, err := p.Store.RecordFailure(ctx, a.ID, "caiu", 1); err != nil {
		t.Fatal(err)
	}
	var down *HostUnavailableError
	if _, err := p.Place(ctx, req("app00003")); !errors.As(err, &down) {
		t.Fatalf("indisponível: %v", err)
	}

	if err := p.Store.MarkLost(ctx, a.ID, "disco morto"); err != nil {
		t.Fatal(err)
	}
	var lost *LostError
	if _, err := p.Place(ctx, req("app00004")); !errors.As(err, &lost) {
		t.Fatalf("perdido: %v", err)
	}
}

func TestPerTenantRefusesWhenItsServerIsFullAndNeverSpillsToAnother(t *testing.T) {
	ctx := context.Background()
	p, _, b := perTenant(t)
	small := addHost(t, p.Store, "vps-pequeno", 4, 100) // limite de segurança de 90%: 3,6 GiB
	addTenant(t, p.Store, "t1", small.ID)
	if _, err := p.Place(ctx, req("app00001")); err != nil {
		t.Fatal(err)
	}
	var nc *NoCapacityError
	if _, err := p.Place(ctx, req("app00002")); !errors.As(err, &nc) {
		t.Fatalf("o 2º ambiente não cabe no servidor do tenant: %v", err)
	}
	if _, err := p.Store.PlacementOf(ctx, "app00002"); err == nil {
		t.Fatal("nada pode ter sido colocado em outro servidor")
	}
	_ = b
}

func TestPerTenantRefusesToPlaceDuringAMoveInsteadOfPlacingAnything(t *testing.T) {
	ctx := context.Background()
	p, a, b := perTenant(t)
	addTenant(t, p.Store, "t1", a.ID)
	if _, err := p.Place(ctx, req("app00001")); err != nil { // já colocado
		t.Fatal(err)
	}
	for _, state := range []string{"queued", "stopping", "copying"} {
		addMove(t, p.Store, "m-"+state, "t1", a.ID, b.ID, state)
		var mv *MovingError
		if _, err := p.Place(ctx, req("app00001")); !errors.As(err, &mv) {
			t.Fatalf("%s: app já colocado deveria receber MovingError: %v", state, err)
		}
		if _, err := p.Place(ctx, req("app0000new")); !errors.As(err, &mv) {
			t.Fatalf("%s: app nunca colocado também: %v", state, err)
		}
		if _, err := p.Store.DB.Write.Exec(`UPDATE tenant_moves SET state = 'canceled' WHERE id = ?`, "m-"+state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Place(ctx, req("app0000new")); err != nil {
		t.Fatalf("depois da movimentação, volta a colocar: %v", err)
	}
}

func TestPerTenantKeepsAnAppAlreadyPlacedElsewhereWhereItIs(t *testing.T) {
	ctx := context.Background()
	p, a, b := perTenant(t)
	addTenant(t, p.Store, "t1", a.ID)
	if _, err := p.Store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, placed_at, updated_at) VALUES ('t1', 'mista001', ?, 't', 't')`, b.ID); err != nil {
		t.Fatal(err)
	}
	pl, err := p.Place(ctx, req("mista001"))
	if err != nil || pl.HostID != b.ID {
		t.Fatalf("colocação mista continua onde está: %+v %v", pl, err)
	}
}

func TestWithoutPerTenantTheChoiceIgnoresTheTenantServer(t *testing.T) {
	ctx := context.Background()
	p, a, b := perTenant(t)
	p.PerTenant = false // standalone: a colocação por ambiente da 005
	addTenant(t, p.Store, "t1", a.ID)
	pl, err := p.Place(ctx, req("app00001"))
	if err != nil || pl.HostID != b.ID {
		t.Fatalf("sem PerTenant escolhe o de maior folga (b): %+v %v", pl, err)
	}
}
