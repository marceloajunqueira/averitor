package wshosts

import (
	"context"
	"errors"
	"testing"
)

func TestTenantRulesRestrictOnlyNewPlacements(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	a := addHost(t, p.Store, "a", 32, 100)
	b := addHost(t, p.Store, "b", 64, 100) // b é bem mais folgado
	r := req("app00001a")

	// sem regra: vai ao mais folgado (b)
	if pl, err := p.Place(ctx, r); err != nil || pl.HostID != b.ID {
		t.Fatalf("sem regra: %+v %v", pl, err)
	}
	// o tenant passa a poder usar só o host a: o ambiente que já está em b continua lá e aparece como fora da regra
	if err := p.Store.SetRules(ctx, "t1", []string{a.ID}, nil); err != nil {
		t.Fatal(err)
	}
	rules, _ := p.Store.RulesOf(ctx, "t1")
	if len(rules.Allow) != 1 || len(rules.Outside) != 1 || rules.Outside[0].AppID != "app00001a" || rules.Outside[0].HostID != b.ID {
		t.Fatalf("regras = %+v", rules)
	}
	if pl, err := p.Place(ctx, r); err != nil || pl.HostID != b.ID || pl.Fresh {
		t.Fatalf("o ambiente já colocado fica onde está: %+v %v", pl, err)
	}
	// ambientes novos, mesmo com b mais vazio, só vão para a
	for _, id := range []string{"app00002a", "app00003a"} {
		if pl, err := p.Place(ctx, req(id)); err != nil || pl.HostID != a.ID {
			t.Fatalf("%s deveria ir a %s: %+v %v", id, a.ID, pl, err)
		}
	}
	// sem folga no host permitido: sem capacidade, mesmo havendo folga no outro
	pct := 50
	_ = p.Store.Update(ctx, a.ID, nil, nil, &pct, nil)
	_ = p.Store.RecordStatus(ctx, a.ID, StatusInfo{APIVersion: APIVersion, MemTotal: 4 * gib, MemAvailable: 4 * gib, DiskTotal: 100 * gib, DiskFree: 100 * gib})
	var nc *NoCapacityError
	if _, err := p.Place(ctx, req("app00004a")); !errors.As(err, &nc) {
		t.Fatalf("sem folga no host permitido = %v", err)
	}
}

func TestExclusiveHostsOnlyTakeTheirTenants(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	dedicated := addHost(t, p.Store, "dedicado", 64, 100)
	shared := addHost(t, p.Store, "compartilhado", 16, 100)
	if err := p.Store.SetRules(ctx, "t1", nil, []string{dedicated.ID}); err != nil {
		t.Fatal(err)
	}
	// o tenant do host exclusivo pode usar qualquer host (sem allow), inclusive o dedicado, que é o mais folgado
	if pl, err := p.Place(ctx, PlaceRequest{TenantID: "t1", AppID: "app00001a", MemBytes: 2 * gib, DiskBytes: gib}); err != nil || pl.HostID != dedicated.ID {
		t.Fatalf("t1: %+v %v", pl, err)
	}
	// outro tenant nunca cai no host exclusivo, mesmo ele sendo o mais folgado
	if pl, err := p.Place(ctx, PlaceRequest{TenantID: "t2", AppID: "app00002a", MemBytes: 2 * gib, DiskBytes: gib}); err != nil || pl.HostID != shared.ID {
		t.Fatalf("t2: %+v %v", pl, err)
	}
	if err := p.Store.SetRules(ctx, "t1", []string{"nao-existe"}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("host inexistente = %v", err)
	}
	// regras vazias liberam tudo
	_ = p.Store.SetRules(ctx, "t1", nil, nil)
	if r, _ := p.Store.RulesOf(ctx, "t1"); len(r.Allow) != 0 || len(r.Exclusive) != 0 {
		t.Fatalf("regras = %+v", r)
	}
}
