package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

// localBackups faz o servidor local valer como um host com backups em memória (os métodos de ambiente vão ao fakeDocker).
type localBackups struct {
	*hostDock
	*wshoststest.Fake
}

func (l localBackups) Start(ctx context.Context, s docker.StartSpec) (*docker.Started, error) {
	return l.hostDock.Start(ctx, s)
}
func (l localBackups) Stop(ctx context.Context, id string) error { return l.hostDock.Stop(ctx, id) }
func (l localBackups) ExecOutput(ctx context.Context, id, u string, c []string, in []byte) (string, error) {
	return l.hostDock.ExecOutput(ctx, id, u, c, in)
}
func (l localBackups) PrepareWorkdir(ctx context.Context, id, n string) error {
	return l.hostDock.PrepareWorkdir(ctx, id, n)
}
func (l localBackups) Attach(ctx context.Context, id string) error { return l.hostDock.Attach(ctx, id) }
func (l localBackups) Reconcile(ctx context.Context) ([]docker.Running, error) {
	return l.hostDock.Reconcile(ctx)
}
func (l localBackups) EnsureDataDir(ctx context.Context, id string) error {
	return l.hostDock.EnsureDataDir(ctx, id)
}
func (l localBackups) CheckImage(context.Context, string) error { return nil }

// Os backups ficam no host do ambiente, com a mesma lista e retenção; a queda de um host não impede os backups dos outros
// e o do host caído é retomado na rodada seguinte (FR-022, SC-010).
func TestBackupsLiveOnTheHostOfTheEnvironmentAndAnOutageDoesNotBlockTheOthers(t *testing.T) {
	e := newWSEnv(t)
	plat, err := platformdb.Open(e.ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer plat.Close()
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(e.ctx)

	localFake, remoteFake := wshoststest.New(), wshoststest.New()
	remoteFake.Images["img"] = true
	local := localBackups{hostDock: &hostDock{f: e.dock}, Fake: localFake}
	router := &wshosts.Router{Store: store, Local: local, Dial: func(*wshosts.Host) (wshosts.HostRuntime, error) { return remoteFake, nil }}
	placer := &wshosts.Placer{Store: store}
	e.svc.Runtime = router
	e.svc.Placer = wshosts.ServiceAdapter{P: placer}

	h := &wshosts.Host{Name: "vps-2"}
	_ = store.Create(e.ctx, h)
	_ = store.SetState(e.ctx, h.ID, wshosts.StateAvailable)
	const gib = int64(1) << 30
	_ = store.RecordStatus(e.ctx, h.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * gib, MemAvailable: 14 * gib, DiskTotal: 200 * gib, DiskFree: 190 * gib})

	_ = store.RecordStatus(e.ctx, wshosts.LocalID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * gib, MemAvailable: 14 * gib, DiskTotal: 200 * gib, DiskFree: 190 * gib})
	// o app 1 vai ao host remoto (o local fica desativado); o app 2 fica no local
	_ = store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	app2 := &apps.App{OrgID: e.org, AreaID: e.area.ID, AIKeyID: e.aiKey.ID, RecipeID: e.app.RecipeID, RecipeVersionID: e.app.RecipeVersionID, Name: "vendas", RepoRef: e.app.RepoRef, PublisherRef: "{}"}
	if err := e.apps.Create(e.ctx, app2); err != nil {
		t.Fatal(err)
	}
	if err := e.apps.CreateWorkspace(e.ctx, &apps.Workspace{OrgID: e.org, AppID: app2.ID, DataPath: "/data/workspaces/" + app2.ID, State: apps.StateStopped}); err != nil {
		t.Fatal(err)
	}
	_ = store.SetState(e.ctx, wshosts.LocalID, wshosts.StateAvailable)
	_ = store.SetState(e.ctx, h.ID, wshosts.StateDisabled)
	if err := (wshosts.ServiceAdapter{P: placer}).Place(e.ctx, e.org, app2.ID, 512<<20, 100<<20, 1000, ""); err != nil {
		t.Fatal(err)
	}
	if p, _ := store.PlacementOf(e.ctx, app2.ID); p.HostID != wshosts.LocalID {
		t.Fatalf("o app 2 deveria estar no local: %+v", p)
	}

	svc := &backups.Service{Runtime: router, Stopper: e.svc, Apps: e.apps, Settings: e.set, Alerts: e.al, DB: e.d, Ctx: e.ctx, Now: func() time.Time { return time.Date(2026, 1, 10, 4, 0, 0, 0, time.UTC) }}

	// backup manual no host remoto: o arquivo fica lá, e a lista é a mesma
	if err := svc.StartBackup(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc, e, e.app.ID)
	list, err := svc.List(e.ctx, e.org, e.app.ID)
	if err != nil || len(list.Backups) != 1 || list.Backups[0].SizeBytes != 1234 {
		t.Fatalf("lista = %+v %v", list, err)
	}
	if len(remoteFake.Backups[e.app.ID]) != 1 || len(localFake.Backups[e.app.ID]) != 0 {
		t.Fatal("o backup fica no host onde o ambiente vive")
	}

	// restaurar: desliga, guarda o estado atual como pre-restore e troca a pasta, tudo no host do ambiente
	name := list.Backups[0].Name
	if err := svc.StartRestore(e.ctx, e.org, e.admin.ID, e.app.ID, name); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc, e, e.app.ID)
	if l, _ := svc.List(e.ctx, e.org, e.app.ID); len(l.Backups) != 2 {
		t.Fatalf("depois de restaurar há o backup pre-restore: %+v", l.Backups)
	}

	// o host remoto cai: a lista dele dá erro claro, e o backup diário dos outros hosts conclui
	_, _ = store.RecordFailure(e.ctx, h.ID, "caiu", 1)
	var un *wshosts.HostUnavailableError
	if _, err := svc.List(e.ctx, e.org, e.app.ID); !errors.As(err, &un) {
		t.Fatalf("lista com o host fora do ar = %v", err)
	}
	if err := svc.RunDaily(e.ctx); err != nil {
		t.Fatalf("a rodada diária não falha por causa de um host indisponível: %v", err)
	}
	if len(localFake.Backups[app2.ID]) != 1 {
		t.Fatalf("o backup diário do app do host que está bem deveria ter saído: %v", localFake.Backups[app2.ID])
	}
	if len(remoteFake.Backups[e.app.ID]) != 2 {
		t.Fatal("nada é mexido no host indisponível")
	}

	// o host volta: a rodada seguinte faz o backup que faltava
	_ = store.RecordStatus(e.ctx, h.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * gib, MemAvailable: 14 * gib, DiskTotal: 200 * gib, DiskFree: 190 * gib})
	if err := svc.RunDaily(e.ctx); err != nil {
		t.Fatal(err)
	}
	autos := 0
	for n := range remoteFake.Backups[e.app.ID] {
		if len(n) > 5 && n[len(n)-len("-auto.tar.gz"):] == "-auto.tar.gz" {
			autos++
		}
	}
	if autos != 1 {
		t.Fatalf("o backup diário do host que voltou: %v", remoteFake.Backups[e.app.ID])
	}

	// apagar um backup e remover tudo agem no host do ambiente
	if err := svc.Delete(e.ctx, e.org, e.admin.ID, e.app.ID, name); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemoveAll(e.ctx, e.app.ID); err != nil || len(remoteFake.Backups[e.app.ID]) != 0 {
		t.Fatalf("RemoveAll: %v %v", err, remoteFake.Backups[e.app.ID])
	}
}

// waitIdle espera o backup ou a restauração em segundo plano terminar.
func waitIdle(t *testing.T, svc *backups.Service, e *wsEnv, appID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if l, err := svc.List(e.ctx, e.org, appID); err == nil && l.Busy == "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a operação de backup não terminou")
}
