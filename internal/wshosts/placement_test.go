package wshosts

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

const gib = int64(1) << 30

// addHost cadastra um host remoto disponível com a capacidade pedida (memória e disco em GiB, tudo livre).
func addHost(t *testing.T, s *Store, name string, memGiB, diskGiB int64) *Host {
	t.Helper()
	ctx := context.Background()
	h := &Host{Name: name}
	if err := s.Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(ctx, h.ID, StateAvailable); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordStatus(ctx, h.ID, StatusInfo{APIVersion: APIVersion, MemTotal: memGiB * gib, MemAvailable: memGiB * gib, DiskTotal: diskGiB * gib, DiskFree: diskGiB * gib}); err != nil {
		t.Fatal(err)
	}
	return h
}

func newPlacer(t *testing.T) (*Placer, *[]string) {
	s := newStore(t)
	var alerts []string
	var mu sync.Mutex
	p := &Placer{Store: s, Alert: func(_ context.Context, kind, _, _ string, _ map[string]any) {
		mu.Lock()
		alerts = append(alerts, kind)
		mu.Unlock()
	}}
	if err := s.EnsureLocal(context.Background()); err != nil {
		t.Fatal(err)
	}
	return p, &alerts
}

func req(app string) PlaceRequest {
	return PlaceRequest{TenantID: "t1", AppID: app, MemBytes: 2 * gib, DiskBytes: 5 * gib}
}

func TestWithoutRemoteHostsTheLocalServerKeepsTodaysBehavior(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	// o servidor local nem informou memória: sem host remoto não há conferência de reserva (a regra de hoje fica no serviço)
	pl, err := p.Place(ctx, req("app00001"))
	if err != nil || pl.HostID != LocalID || !pl.Fresh {
		t.Fatalf("Place = %+v %v", pl, err)
	}
	again, err := p.Place(ctx, req("app00001"))
	if err != nil || again.HostID != LocalID || again.Fresh {
		t.Fatalf("segunda vez = %+v %v", again, err)
	}
	if err := p.Store.SetState(ctx, LocalID, StateDisabled); err != nil {
		t.Fatal(err)
	}
	var nc *NoCapacityError
	if _, err := p.Place(ctx, req("app00002")); !errors.As(err, &nc) {
		t.Fatalf("local desativado e sem outro host = %v", err)
	}
}

func TestPlacementPrefersTheHostWithMoreRoomAndNeverExceedsTheLimit(t *testing.T) {
	p, alerts := newPlacer(t)
	ctx := context.Background()
	small := addHost(t, p.Store, "pequeno", 8, 100)
	big := addHost(t, p.Store, "grande", 32, 100)
	// o local fica sem capacidade informada, então não serve quando há remoto (precisa de memória informada)
	pl, err := p.Place(ctx, req("app00001"))
	if err != nil || pl.HostID != big.ID {
		t.Fatalf("deveria ir ao host com mais folga: %+v %v", pl, err)
	}
	_ = p.Confirm(ctx, "app00001")

	// 8 GiB × 90% = 7,2 GiB: cabem 3 ambientes de 2 GiB no pequeno, o 4º não
	_ = p.Store.SetState(ctx, big.ID, StateDisabled)
	for i := 0; i < 3; i++ {
		pl, err := p.Place(ctx, req(fmt.Sprintf("small%03d", i)))
		if err != nil || pl.HostID != small.ID {
			t.Fatalf("ambiente %d: %+v %v", i, pl, err)
		}
		_ = p.Confirm(ctx, pl.AppID)
	}
	var nc *NoCapacityError
	if _, err := p.Place(ctx, req("small003")); !errors.As(err, &nc) {
		t.Fatalf("o 4º não cabe: %v", err)
	}
	if _, err := p.Store.PlacementOf(ctx, "small003"); err == nil {
		t.Fatal("sem capacidade nada é gravado")
	}
	if len(*alerts) == 0 || (*alerts)[len(*alerts)-1] != "host_no_capacity" {
		t.Fatalf("alertas = %v", *alerts)
	}

	// desligar um ambiente libera a reserva
	_ = p.Stopped(ctx, "small000")
	if pl, err := p.Place(ctx, req("small003")); err != nil || pl.HostID != small.ID {
		t.Fatalf("depois de liberar: %+v %v", pl, err)
	}
}

func TestReservationNeverExceedsPhysicalMemoryEvenWithA99PercentLimit(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	h := addHost(t, p.Store, "h", 4, 100)
	pct := 99
	_ = p.Store.Update(ctx, h.ID, nil, nil, &pct, nil)
	// 4 GiB × 99% = 3,96 GiB: um ambiente de 2 GiB cabe, dois de 2 GiB (4 GiB) passariam da memória física
	if pl, err := p.Place(ctx, req("a0000001")); err != nil {
		t.Fatal(err)
	} else {
		_ = p.Confirm(ctx, pl.AppID)
	}
	if _, err := p.Place(ctx, req("a0000002")); err == nil {
		t.Fatal("a soma dos limites não pode passar da memória física")
	}
}

func TestRealUsageAtTheLimitBlocksNewEnvironmentsButNeverStopsRunningOnes(t *testing.T) {
	p, alerts := newPlacer(t)
	ctx := context.Background()
	h := addHost(t, p.Store, "h", 16, 100)
	// 15 GiB em uso de 16 (93%): acima do limite de 90%
	_ = p.Store.RecordStatus(ctx, h.ID, StatusInfo{APIVersion: APIVersion, MemTotal: 16 * gib, MemAvailable: 1 * gib, EnvMemUsed: 0, DiskTotal: 100 * gib, DiskFree: 90 * gib})
	if _, err := p.Place(ctx, req("a0000001")); err == nil {
		t.Fatal("uso real acima do limite deve recusar")
	}
	if len(*alerts) == 0 {
		t.Fatal("deveria alertar")
	}
	// o que não é ambiente (Averitor, Coolify) é descontado da folga: 6 GiB de base + 2 reservados + 2 novos = 10 < 14,4
	_ = p.Store.RecordStatus(ctx, h.ID, StatusInfo{APIVersion: APIVersion, MemTotal: 16 * gib, MemAvailable: 10 * gib, DiskTotal: 100 * gib, DiskFree: 90 * gib})
	if _, err := p.Place(ctx, req("a0000002")); err != nil {
		t.Fatalf("com folga: %v", err)
	}
}

func TestDiskLimitUsesRealUsagePlusTheNewEnvironment(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	h := addHost(t, p.Store, "h", 32, 100)
	_ = p.Store.RecordStatus(ctx, h.ID, StatusInfo{APIVersion: APIVersion, MemTotal: 32 * gib, MemAvailable: 32 * gib, DiskTotal: 100 * gib, DiskFree: 7 * gib})
	// 93 GiB usados + 5 do novo = 98 > 90
	if _, err := p.Place(ctx, req("a0000001")); err == nil {
		t.Fatal("disco acima do limite")
	}
}

func TestOnlyAvailableCompatibleHostsReceiveNewEnvironments(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	h := addHost(t, p.Store, "h", 32, 100)
	for name, mutate := range map[string]func(){
		"desativado":      func() { _ = p.Store.SetState(ctx, h.ID, StateDisabled) },
		"em esvaziamento": func() { _ = p.Store.SetState(ctx, h.ID, StateDraining) },
		"indisponível": func() {
			_ = p.Store.SetState(ctx, h.ID, StateAvailable)
			_, _ = p.Store.RecordFailure(ctx, h.ID, "x", 1)
		},
		"incompatível": func() {
			_ = p.Store.SetState(ctx, h.ID, StateAvailable)
			_ = p.Store.RecordStatus(ctx, h.ID, StatusInfo{APIVersion: APIVersion + 5, MemTotal: 32 * gib, MemAvailable: 32 * gib, DiskTotal: 100 * gib, DiskFree: 100 * gib})
		},
	} {
		mutate()
		if _, err := p.Place(ctx, req("a0000001")); err == nil {
			t.Errorf("host %s não pode receber ambiente novo", name)
		}
	}
}

func TestAnEnvironmentAlwaysReturnsToItsHostAndNeverMovesWhenItIsDown(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	a := addHost(t, p.Store, "a", 32, 100)
	b := addHost(t, p.Store, "b", 64, 100)
	pl, err := p.Place(ctx, req("a0000001"))
	if err != nil || pl.HostID != b.ID {
		t.Fatalf("primeira colocação: %+v %v", pl, err)
	}
	_ = p.Stopped(ctx, "a0000001")
	// o outro host ficou muito mais folgado; o ambiente continua no seu
	_ = p.Store.RecordStatus(ctx, a.ID, StatusInfo{APIVersion: APIVersion, MemTotal: 512 * gib, MemAvailable: 512 * gib, DiskTotal: 1000 * gib, DiskFree: 1000 * gib})
	if again, err := p.Place(ctx, req("a0000001")); err != nil || again.HostID != b.ID || again.Fresh {
		t.Fatalf("volta ao mesmo host: %+v %v", again, err)
	}
	// host desativado: o ambiente que já vive nele segue podendo ligar
	_ = p.Store.SetState(ctx, b.ID, StateDisabled)
	if _, err := p.Place(ctx, req("a0000001")); err != nil {
		t.Fatalf("desativar só impede colocações novas: %v", err)
	}
	// indisponível: recusa, sem trocar de host
	_, _ = p.Store.RecordFailure(ctx, b.ID, "caiu", 1)
	var un *HostUnavailableError
	if _, err := p.Place(ctx, req("a0000001")); !errors.As(err, &un) {
		t.Fatalf("host indisponível = %v", err)
	}
	if cur, _ := p.Store.PlacementOf(ctx, "a0000001"); cur.HostID != b.ID {
		t.Fatal("nunca troca de host sozinho")
	}
	// perdido
	_ = p.Store.MarkLost(ctx, b.ID, "morreu")
	var lost *LostError
	if _, err := p.Place(ctx, req("a0000001")); !errors.As(err, &lost) {
		t.Fatalf("host perdido = %v", err)
	}
}

func TestConcurrentPlacementsNeverOverbookAHost(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	h := addHost(t, p.Store, "h", 24, 1000) // 24 × 90% = 21,6 GiB → 10 ambientes de 2 GiB
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pl, err := p.Place(ctx, req(fmt.Sprintf("conc%04d", i)))
			if err == nil {
				_ = p.Confirm(ctx, pl.AppID)
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if ok != 10 {
		t.Fatalf("colocados = %d, esperava exatamente 10", ok)
	}
	var n int
	_ = p.Store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_placements WHERE host_id = ?`, h.ID).Scan(&n)
	if n != 10 {
		t.Fatalf("linhas = %d", n)
	}
}

type imgRuntime struct{ HostRuntime }

func (r imgRuntime) CheckImage(_ context.Context, _ string) error {
	return errors.New("sem imagem")
}

func TestAHostThatCannotGetTheImageIsSkipped(t *testing.T) {
	p, alerts := newPlacer(t)
	ctx := context.Background()
	bad := addHost(t, p.Store, "sem-imagem", 64, 100)
	good := addHost(t, p.Store, "com-imagem", 32, 100)
	p.Runtime = func(id string) (HostRuntime, error) {
		if id == bad.ID {
			return imgRuntime{}, nil
		}
		return okRuntime{}, nil
	}
	r := req("a0000001")
	r.Image = "ghcr.io/x/ws:latest"
	pl, err := p.Place(ctx, r)
	if err != nil || pl.HostID != good.ID {
		t.Fatalf("deveria pular o host sem imagem: %+v %v", pl, err)
	}
	found := false
	for _, k := range *alerts {
		found = found || k == "host_image"
	}
	if !found {
		t.Fatalf("alertas = %v", *alerts)
	}
	var n int
	_ = p.Store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_placements WHERE host_id = ?`, bad.ID).Scan(&n)
	if n != 0 {
		t.Fatal("a reserva no host sem imagem precisa ser desfeita")
	}
}

type okRuntime struct{ HostRuntime }

func (okRuntime) CheckImage(context.Context, string) error { return nil }
