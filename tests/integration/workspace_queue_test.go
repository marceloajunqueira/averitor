package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/runtime/docker"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/jobs"
	"github.com/craftero/craftero/internal/workspaces"
)

func (e *wsEnv) extraApp(t *testing.T, name string) *apps.App {
	t.Helper()
	a := &apps.App{OrgID: e.org, AreaID: e.area.ID, AIKeyID: e.aiKey.ID, RecipeID: e.app.RecipeID, RecipeVersionID: e.app.RecipeVersionID, Name: name, RepoRef: e.app.RepoRef, PublisherRef: "{}"}
	if err := e.apps.Create(e.ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := e.apps.CreateWorkspace(e.ctx, &apps.Workspace{OrgID: e.org, AppID: a.ID, DataPath: "/data/workspaces/" + a.ID, State: apps.StateStopped}); err != nil {
		t.Fatal(err)
	}
	return a
}

func (e *wsEnv) waitStatus(t *testing.T, appID, want string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if st, err := e.svc.Status(e.ctx, e.admin, appID); err == nil && st.State == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("o app %s não chegou a %q", appID, want)
}

func TestStartsBeyondTheLimitWaitInTheQueueAndNoneIsLost(t *testing.T) {
	e := newWSEnv(t)
	e.dock.gate = make(chan struct{})
	e.svc.Queue = &jobs.Queue{Limits: map[string]int{jobs.ClassStart: 1}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)

	b, c := e.extraApp(t, "folha"), e.extraApp(t, "compras")
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID) // o pedido volta na hora, sem esperar o Docker
	if err != nil || !res.Started {
		t.Fatalf("Open = %+v %v", res, err)
	}
	if err := e.svc.Resume(e.ctx, e.admin, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Resume(e.ctx, e.admin, c.ID); err != nil {
		t.Fatal(err)
	}

	waitUntil(t, func() bool {
		st, _ := e.svc.Status(e.ctx, e.admin, e.app.ID)
		return st != nil && st.State == "starting"
	})
	if st, _ := e.svc.Status(e.ctx, e.admin, b.ID); st == nil || st.State != "queued" || st.Position != 1 {
		t.Fatalf("segundo = %+v", st)
	}
	if st, _ := e.svc.Status(e.ctx, e.admin, c.ID); st == nil || st.State != "queued" || st.Position != 2 {
		t.Fatalf("terceiro = %+v", st)
	}

	close(e.dock.gate)
	for _, id := range []string{e.app.ID, b.ID, c.ID} {
		e.waitStatus(t, id, "running")
	}
	e.dock.mu.Lock()
	defer e.dock.mu.Unlock()
	if e.dock.peak != 1 {
		t.Fatalf("o limite era 1, mas %d ligações correram juntas", e.dock.peak)
	}
	if len(e.dock.workdirs) != 3 || !contains(e.dock.workdirs, ":"+e.app.Name) {
		t.Fatalf("a pasta de cada app deve ser preparada antes de ligar: %v", e.dock.workdirs)
	}
	if !contains(e.dock.execs, "name=Maria Silva") {
		t.Fatalf("a identidade do commit deve ser gravada depois da ligação: %v", e.dock.execs)
	}
}

func TestTheLastFreeSlotIsUsableByAQueuedStart(t *testing.T) {
	e := newWSEnv(t)
	cur, _ := e.set.Get(e.ctx, e.org)
	_, _ = e.set.Save(e.ctx, e.org, settingsUpdateWith(cur, func(s *settingsT) { s.MaxRunning = 2 }))
	e.svc.Queue = &jobs.Queue{DefaultLimit: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)

	other := e.extraApp(t, "outro")
	ows, _ := e.apps.WorkspaceByApp(e.ctx, other.ID)
	_ = e.apps.SetWorkspaceRuntime(e.ctx, ows.ID, apps.StateRunning, "c", "n")

	// 1 ligado de 2: o ambiente que espera na fila já conta como "iniciando" e não pode se bloquear sozinho
	if err := e.svc.Resume(e.ctx, e.admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	e.waitStatus(t, e.app.ID, "running")

	third := e.extraApp(t, "terceiro")
	if err := e.svc.Resume(e.ctx, e.admin, third.ID); !errors.Is(err, workspaces.ErrCapacityFull) {
		t.Fatalf("com 2 de 2 ligados o pedido deve ser recusado na hora: %v", err)
	}
}

func TestAFailedQueuedStartIsReportedAndReleasesTheLock(t *testing.T) {
	e := newWSEnv(t)
	e.dock.startErr = context.DeadlineExceeded
	e.svc.Queue = &jobs.Queue{DefaultLimit: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)

	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		if _, err := e.svc.Status(e.ctx, e.maria, e.app.ID); err != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := e.svc.Status(e.ctx, e.maria, e.app.ID); err == nil {
		t.Fatal("a falha deve aparecer no status")
	}
	if h, _ := e.lock.Current(e.ctx, e.state(t).ID); h != nil {
		t.Fatalf("o bloqueio deve ser liberado: %+v", h)
	}
	e.dock.startErr = nil
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("depois da falha outra pessoa consegue abrir: %v", err)
	}
	e.waitStatus(t, e.app.ID, "running")
}

func TestStopsGoThroughTheirOwnQueueAndTheSweepDoesNotRepeatThem(t *testing.T) {
	e := newWSEnv(t)
	e.svc.Queue = &jobs.Queue{DefaultLimit: 2}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)
	if err := e.svc.Resume(e.ctx, e.admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	e.waitStatus(t, e.app.ID, "running")
	if err := e.svc.RequestStop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t).State; got != apps.StateStopped {
		t.Fatalf("estado = %s", got)
	}
}

func TestAnEnvironmentThatExitsRightAfterStartingShowsWhyToWhoOpenedIt(t *testing.T) {
	e := newWSEnv(t)
	e.dock.startErr = &docker.StartError{ExitCode: 1, Log: "install: cannot open '/run/craftero/deploy-key': Permission denied token=abc123segredo"}
	e.svc.Queue = &jobs.Queue{DefaultLimit: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	var statusErr error
	for i := 0; i < 400; i++ {
		if _, statusErr = e.svc.Status(e.ctx, e.maria, e.app.ID); statusErr != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var coded apierr.Coded
	if !errors.As(statusErr, &coded) {
		t.Fatalf("o erro deveria ter código de API: %v", statusErr)
	}
	ae := coded.APIError()
	detail, _ := ae.Params["detail"].(string)
	if ae.Code != "workspace.start_failed" || !strings.Contains(detail, "código 1") || !strings.Contains(detail, "Permission denied") {
		t.Fatalf("erro = %+v", ae)
	}
	if strings.Contains(detail, "abc123segredo") {
		t.Fatalf("segredo vazou: %s", detail)
	}
}

func TestAnEnvironmentThatDiesAfterTheStartShowsItsLogInsteadOfAnInternalError(t *testing.T) {
	e := newWSEnv(t)
	e.dock.execErr = &docker.StartError{ExitCode: 137, Log: "code-server: erro ao abrir a pasta"}
	e.svc.Queue = &jobs.Queue{DefaultLimit: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.Queue.Start(ctx)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	var statusErr error
	for i := 0; i < 400; i++ {
		if _, statusErr = e.svc.Status(e.ctx, e.maria, e.app.ID); statusErr != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var coded apierr.Coded
	if !errors.As(statusErr, &coded) {
		t.Fatalf("erro = %v", statusErr)
	}
	ae := coded.APIError()
	if detail, _ := ae.Params["detail"].(string); ae.Code != "workspace.start_failed" || !strings.Contains(detail, "código 137") || !strings.Contains(detail, "code-server") {
		t.Fatalf("erro = %+v", ae)
	}
}
