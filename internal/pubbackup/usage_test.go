package pubbackup

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/providers"
)

type usagePublisher struct {
	*fakePublisher
	state string
	mem   uint64
	err   error
}

func (u *usagePublisher) Usage(context.Context, providers.RemoteApp) (string, uint64, uint64, error) {
	return u.state, u.mem, 7, u.err
}

func TestPublishedUsageRecordsWhyAnAppCannotBeMonitored(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	read := func() State {
		st, err := e.svc.Repo.State(ctx, e.app.App)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	// destino sem a capacidade de consumo
	state, mem, _, err := e.svc.PublishedUsage(ctx, e.org, e.app.App)
	if err != nil || state != providers.UsageUnknown || mem != 0 {
		t.Fatalf("sem capacidade = %s %d %v", state, mem, err)
	}
	if st := read(); st.Monitoring != "unavailable" || st.MonitoringReason != MonitorUnsupported {
		t.Fatalf("estado = %+v", st)
	}

	// com a capacidade: soma os contêineres e marca ok
	up := &usagePublisher{fakePublisher: e.pub, state: providers.UsageRunning, mem: 123}
	e.targets.pub = up
	state, mem, cpu, err := e.svc.PublishedUsage(ctx, e.org, e.app.App)
	if err != nil || state != providers.UsageRunning || mem != 123 || cpu != 7 {
		t.Fatalf("com capacidade = %s %d %d %v", state, mem, cpu, err)
	}
	if st := read(); st.Monitoring != "ok" || st.MonitoringReason != "" || st.AppState != "running" {
		t.Fatalf("estado = %+v", st)
	}

	// app em outro servidor: sem erro, com motivo
	up.err = providers.ErrNotLocal
	if state, _, _, err := e.svc.PublishedUsage(ctx, e.org, e.app.App); err != nil || state != providers.UsageUnknown {
		t.Fatalf("outro servidor = %s %v", state, err)
	}
	if st := read(); st.Monitoring != "unavailable" || st.MonitoringReason != MonitorNotFoundHere {
		t.Fatalf("estado = %+v", st)
	}

	// falha inesperada: volta o erro e o motivo é registrado
	up.err = context.DeadlineExceeded
	if _, _, _, err := e.svc.PublishedUsage(ctx, e.org, e.app.App); err == nil {
		t.Fatal("falha inesperada deve voltar como erro")
	}
	if st := read(); st.MonitoringReason != MonitorReadFailed {
		t.Fatalf("estado = %+v", st)
	}

	// app parado: monitorado, sem consumo
	up.err, up.state, up.mem = nil, providers.UsageStopped, 0
	if state, _, _, err := e.svc.PublishedUsage(ctx, e.org, e.app.App); err != nil || state != providers.UsageStopped {
		t.Fatalf("parado = %s %v", state, err)
	}
	if st := read(); st.Monitoring != "ok" || st.AppState != "stopped" {
		t.Fatalf("estado = %+v", st)
	}
}

func TestMonitorRowsBandsAndManagedOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	rows, err := e.svc.MonitorRows(ctx, e.org)
	if err != nil || len(rows) != 1 || rows[0].StorageBytes != nil || rows[0].Band != 0 || rows[0].LimitBytes != 5<<30 {
		t.Fatalf("sem medição = %+v %v", rows, err)
	}
	for used, band := range map[int64]int{3 << 30: 0, 4 << 30: 80, 5 << 30: 100, 6 << 30: 100} {
		u := used
		if err := e.svc.Repo.UpdateState(ctx, e.app.App, func(st *State) { st.VolumesBytes = &u }); err != nil {
			t.Fatal(err)
		}
		if rows, _ := e.svc.MonitorRows(ctx, e.org); rows[0].Band != band {
			t.Fatalf("%d bytes: faixa %d, quero %d", used, rows[0].Band, band)
		}
	}
	// app sem publicação gerenciada não entra
	if _, err := e.d.Write.Exec(`UPDATE apps SET publisher_ref = '{}' WHERE id = ?`, e.app.App); err != nil {
		t.Fatal(err)
	}
	if rows, _ := e.svc.MonitorRows(ctx, e.org); len(rows) != 0 {
		t.Fatalf("apps não gerenciados não são monitorados: %+v", rows)
	}
}
