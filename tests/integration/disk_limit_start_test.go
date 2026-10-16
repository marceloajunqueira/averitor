package integration

import (
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/workspaces"
)

func TestStartIsRefusedAboveDiskLimitButRunningEnvironmentIsKept(t *testing.T) {
	e := newWSEnv(t) // Receita com diskMB = 100
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	// o agendador mede 150 MB: alerta disk_limit, mas o ambiente em uso não é derrubado
	e.usage[e.app.ID] = 150 << 20
	ws := e.state(t)
	if err := e.disk.MeasureApp(e.ctx, e.app, ws); err != nil {
		t.Fatal(err)
	}
	list, _ := e.al.List(e.ctx, e.org, true, 5)
	if len(list) != 1 || list[0].Kind != alerts.KindDiskLimit {
		t.Fatalf("alertas = %+v", list)
	}
	if e.state(t).State != apps.StateRunning {
		t.Fatal("o ambiente em uso não pode ser derrubado pelo limite de disco")
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("abrir um ambiente já ligado continua permitido: %v", err)
	}

	// depois de parar, novo start é recusado e nada é criado
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	starts := len(e.dock.started)
	e.dock.started = map[string]docker.StartSpec{}
	_, err := e.svc.Open(e.ctx, e.joao, e.app.ID)
	if !errors.Is(err, workspaces.ErrDiskLimit) {
		t.Fatalf("start acima do limite: %v", err)
	}
	if len(e.dock.started) != 0 || starts == 0 {
		t.Fatalf("nenhum contêiner deve ser criado (starts=%d, novos=%d)", starts, len(e.dock.started))
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h != nil {
		t.Fatal("o start recusado não pode deixar bloqueio")
	}
}
