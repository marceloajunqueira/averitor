package wshosts

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHealthRecordsOneSamplePerCheckAndKeepsOnlyTheLast24Hours(t *testing.T) {
	e := newHealth(t)
	ctx := context.Background()
	e.remote.st.CPUs, e.remote.st.CPUPercent = 4, 35
	for i := 0; i < 3; i++ {
		e.tick()
	}
	got, err := e.Store.Samples(ctx, e.host.ID, 24)
	if err != nil || len(got) != 3 {
		t.Fatalf("Samples = %+v %v (uma por verificação)", got, err)
	}
	if got[0].MemUsed != 4*gib || got[0].MemTotal != 16*gib || got[0].DiskUsed != 50*gib || got[0].CPUPercent != 35 {
		t.Fatalf("amostra = %+v", got[0])
	}
	if got[0].At >= got[2].At {
		t.Fatalf("da mais antiga à mais nova: %v", got)
	}

	for _, h := range []int{0, 25, -1} {
		if _, err := e.Store.Samples(ctx, e.host.ID, h); !errors.Is(err, ErrBadHours) {
			t.Fatalf("hours=%d deveria ser recusado: %v", h, err)
		}
	}
	// o relógio avança 23 h e 30 min: só as amostras novas cabem em 1 h, e todas em 24 h
	*e.clock = e.clock.Add(23*time.Hour + 30*time.Minute)
	e.tick()
	if recent, _ := e.Store.Samples(ctx, e.host.ID, 1); len(recent) != 1 {
		t.Fatalf("na última hora: %d", len(recent))
	}
	if all, _ := e.Store.Samples(ctx, e.host.ID, 24); len(all) != 4 {
		t.Fatalf("em 24 h: %d", len(all))
	}
	*e.clock = e.clock.Add(2 * time.Hour) // as três primeiras passam de 24 h
	if all, _ := e.Store.Samples(ctx, e.host.ID, 24); len(all) != 1 {
		t.Fatalf("passadas 24 h só resta a nova: %d", len(all))
	}
}

func TestPurgeDropsSamplesOlderThanSevenDaysAndKeepsTheRest(t *testing.T) {
	e := newHealth(t)
	ctx := context.Background()
	e.tick() // 10:00 do dia 27
	*e.clock = e.clock.Add(6*24*time.Hour + 23*time.Hour)
	e.tick()                              // 6 dias e 23 h depois
	*e.clock = e.clock.Add(2 * time.Hour) // a primeira tem 7 dias e 1 h; a segunda, 1 h
	if err := e.Store.PurgeOldSamples(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.Store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_samples WHERE host_id = ?`, e.host.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("restaram %d amostras (esperado só a recente)", n)
	}
}

func TestProtectionAlertOnlyWhenRealUseExceedsTheSafetyLimitAndOnlyForTheSuperAdmin(t *testing.T) {
	e := newHealth(t)
	e.tick()
	for _, a := range *e.alerts {
		if a == "server_capacity" {
			t.Fatalf("dentro do limite não há alerta: %v", *e.alerts)
		}
	}
	// 15 GiB de 16 usados: acima dos 90%
	e.remote.st.MemAvailable = 1 * gib
	e.tick()
	n := 0
	for _, a := range *e.alerts {
		if a == "server_capacity" {
			n++
		}
	}
	if n == 0 {
		t.Fatalf("a memória real acima do limite deveria alertar: %v", *e.alerts)
	}
	if r := Protecting(e.state(t)); r != "memory" {
		t.Fatalf("Protecting = %q", r)
	}
	e.remote.st.MemAvailable = 12 * gib
	e.remote.st.DiskFree = 5 * gib // disco 97% usado
	e.tick()
	if r := Protecting(e.state(t)); r != "disk" {
		t.Fatalf("Protecting = %q", r)
	}
	e.remote.st.DiskFree = 150 * gib
	e.tick()
	if r := Protecting(e.state(t)); r != "" {
		t.Fatalf("de volta ao normal: %q", r)
	}
}
