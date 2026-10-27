package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/workspaces"
	"github.com/averitor/averitor/internal/wshosts"
)

// hostDock faz um fakeDocker valer como o runtime de um host (o resto da interface não é usado nestes testes).
type hostDock struct {
	wshosts.HostRuntime
	f       *fakeDocker
	ensured []string
}

func (h *hostDock) Start(ctx context.Context, s docker.StartSpec) (*docker.Started, error) {
	return h.f.Start(ctx, s)
}
func (h *hostDock) Stop(ctx context.Context, id string) error { return h.f.Stop(ctx, id) }
func (h *hostDock) ExecOutput(ctx context.Context, id, u string, c []string, in []byte) (string, error) {
	return h.f.ExecOutput(ctx, id, u, c, in)
}
func (h *hostDock) PrepareWorkdir(ctx context.Context, id, n string) error {
	return h.f.PrepareWorkdir(ctx, id, n)
}
func (h *hostDock) Attach(ctx context.Context, id string) error { return h.f.Attach(ctx, id) }
func (h *hostDock) Reconcile(ctx context.Context) ([]docker.Running, error) {
	return h.f.Reconcile(ctx)
}
func (h *hostDock) EnsureDataDir(_ context.Context, id string) error {
	h.ensured = append(h.ensured, id)
	return nil
}
func (h *hostDock) CheckImage(context.Context, string) error { return nil }

// hostsWSEnv liga o serviço de ambientes a dois hosts (o local e um remoto), cada um com o seu fakeDocker.
type hostsWSEnv struct {
	*wsEnv
	store  *wshosts.Store
	router *wshosts.Router
	local  *hostDock
	remote *hostDock
	rhost  *wshosts.Host
}

func newHostsWSEnv(t *testing.T) *hostsWSEnv {
	t.Helper()
	e := newWSEnv(t)
	plat, err := platformdb.Open(e.ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(e.ctx)

	local := &hostDock{f: e.dock}
	remote := &hostDock{f: &fakeDocker{dir: t.TempDir(), started: map[string]docker.StartSpec{}, running: map[string]bool{}}}
	router := &wshosts.Router{Store: store, Local: local, Dial: func(*wshosts.Host) (wshosts.HostRuntime, error) { return remote, nil }}
	placer := &wshosts.Placer{Store: store, Runtime: func(id string) (wshosts.HostRuntime, error) { return router.RuntimeOfHost(e.ctx, id) }}
	e.svc.Runtime = router
	e.svc.Placer = wshosts.ServiceAdapter{P: placer}

	h := &wshosts.Host{Name: "vps-2"}
	if err := store.Create(e.ctx, h); err != nil {
		t.Fatal(err)
	}
	_ = store.SetState(e.ctx, h.ID, wshosts.StateAvailable)
	const gib = int64(1) << 30
	_ = store.RecordStatus(e.ctx, h.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * gib, MemAvailable: 14 * gib, DiskTotal: 200 * gib, DiskFree: 190 * gib})
	_ = store.RecordStatus(e.ctx, wshosts.LocalID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * gib, MemAvailable: 14 * gib, DiskTotal: 200 * gib, DiskFree: 190 * gib})
	return &hostsWSEnv{wsEnv: e, store: store, router: router, local: local, remote: remote, rhost: h}
}

func (e *hostsWSEnv) placement(t *testing.T) *wshosts.Placement {
	t.Helper()
	p, err := e.store.PlacementOf(e.ctx, e.app.ID)
	if err != nil {
		t.Fatalf("o ambiente deveria ter colocação: %v", err)
	}
	return p
}

func TestStartPlacesTheEnvironmentOnTheHostWithRoomAndItStaysThere(t *testing.T) {
	e := newHostsWSEnv(t)
	// o servidor local não recebe ambientes novos: o primeiro start decide o host remoto
	if err := e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	spec, ok := e.remote.f.started[e.app.ID]
	if !ok || len(e.dock.started) != 0 {
		t.Fatalf("o ambiente deveria ter ligado só no remoto (remoto=%v, local=%d)", ok, len(e.dock.started))
	}
	if spec.MemoryB != 512<<20 || len(spec.Files) == 0 || len(spec.Caches) != 1 {
		t.Fatalf("o remoto recebe o mesmo pedido do local (limites, arquivos de execução, cache): %+v", spec)
	}
	if len(e.remote.ensured) != 1 || len(e.remote.f.workdirs) != 1 {
		t.Fatalf("a pasta de dados e a do app nascem no host escolhido: %v %v", e.remote.ensured, e.remote.f.workdirs)
	}
	if md, err := os.ReadFile(filepath.Join(e.remote.f.LocalRunDir(e.app.ID), "AGENTS.md")); err != nil || len(md) == 0 {
		t.Fatalf("o AGENTS.md vai ao host do ambiente: %v", err)
	}
	if p := e.placement(t); p.HostID != e.rhost.ID || !p.Running || p.MemBytes != 512<<20 || p.PendingSince != "" {
		t.Fatalf("colocação = %+v", p)
	}

	// desligar libera a reserva, mas o ambiente continua no mesmo host mesmo com o local liberado e mais vazio
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if p := e.placement(t); p.Running || p.HostID != e.rhost.ID {
		t.Fatalf("depois de parar = %+v", p)
	}
	if err := e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateAvailable); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.dock.started) != 0 || e.placement(t).HostID != e.rhost.ID {
		t.Fatal("o ambiente volta sempre ao host dele")
	}
}

func TestStartWithoutCapacityLeavesTheEnvironmentStoppedAndAlerts(t *testing.T) {
	e := newHostsWSEnv(t)
	var alerts []string
	placer := &wshosts.Placer{Store: e.store, Alert: func(_ context.Context, kind, _, _ string, _ map[string]any) { alerts = append(alerts, kind) }}
	e.svc.Placer = wshosts.ServiceAdapter{P: placer}
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled)
	_ = e.store.SetState(e.ctx, e.rhost.ID, wshosts.StateDisabled)

	_, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if !errors.Is(err, workspaces.ErrCapacityFull) {
		t.Fatalf("sem capacidade a pessoa vê o erro de limite de ambientes de sempre: %v", err)
	}
	if ws := e.state(t); ws.State != "stopped" {
		t.Fatalf("o ambiente continua desligado, está %q", ws.State)
	}
	if _, err := e.store.PlacementOf(e.ctx, e.app.ID); err == nil {
		t.Fatal("nada é gravado sem capacidade")
	}
	if len(e.dock.started) != 0 || len(e.remote.f.started) != 0 {
		t.Fatal("nenhum ambiente deveria ter ligado")
	}
	if len(alerts) == 0 || alerts[len(alerts)-1] != "host_no_capacity" {
		t.Fatalf("o super admin deveria ser alertado: %v", alerts)
	}
}

func TestAnEnvironmentOnAnUnavailableHostIsNeverMovedNorStartedElsewhere(t *testing.T) {
	e := newHostsWSEnv(t)
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateAvailable)
	_, _ = e.store.RecordFailure(e.ctx, e.rhost.ID, "caiu", 1)

	_, err := e.svc.Open(e.ctx, e.joao, e.app.ID)
	var un *wshosts.HostUnavailableError
	if !errors.As(err, &un) {
		t.Fatalf("host indisponível = %v", err)
	}
	if len(e.dock.started) != 0 {
		t.Fatal("nunca liga em outro host")
	}
	if ws := e.state(t); ws.State != "stopped" {
		t.Fatalf("o ambiente não vira erro por causa do host: %q", ws.State)
	}
	if e.placement(t).HostID != e.rhost.ID {
		t.Fatal("a colocação não muda")
	}
}

func TestWithoutRemoteHostsTheLocalServerBehavesAsBefore(t *testing.T) {
	e := newHostsWSEnv(t)
	// sem host remoto cadastrado (só o servidor local), colocação e reservas seguem a regra de hoje
	_ = e.store.MarkLost(e.ctx, e.rhost.ID, "removido")
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.dock.started[e.app.ID]; !ok {
		t.Fatal("deveria ligar no servidor local")
	}
	if p := e.placement(t); p.HostID != wshosts.LocalID || !p.Running {
		t.Fatalf("colocação = %+v", p)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if p := e.placement(t); p.Running {
		t.Fatalf("depois de parar = %+v", p)
	}
}

// Um host fora do ar é contido: o ambiente dele aparece como indisponível (nunca parado), nada é desligado, marcado com erro nem
// recriado, os jobs pulam o host e tudo volta quando ele responde (FR-014, FR-016, SC-004).
func TestAHostOutageIsContainedAndEverythingComesBack(t *testing.T) {
	e := newHostsWSEnv(t)
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	ws := e.state(t)
	if got := e.svc.DisplayState(e.ctx, e.app, ws); got != "running" && got != "starting" {
		t.Fatalf("com o host bem o estado é o de sempre: %q", got)
	}

	_, _ = e.store.RecordFailure(e.ctx, e.rhost.ID, "caiu", 1)
	if got := e.svc.DisplayState(e.ctx, e.app, e.state(t)); got != "unavailable" {
		t.Fatalf("o ambiente do host caído aparece como indisponível: %q", got)
	}

	// desligar não muda nada (o ambiente não vira erro por causa da queda)
	var un *wshosts.HostUnavailableError
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); !errors.As(err, &un) {
		t.Fatalf("Stop = %v", err)
	}
	if st := e.state(t).State; st != "running" {
		t.Fatalf("o estado gravado não muda: %q", st)
	}

	// o desligamento por inatividade só é decidido quando a central voltar a enxergar o host
	_, _ = e.d.Write.Exec(`UPDATE workspaces SET ttl_started_at = ? WHERE app_id = ?`, e.clock().Add(-48*time.Hour).Format(time.RFC3339Nano), e.app.ID)
	e.advance(time.Hour)
	if err := e.svc.Sweep(e.ctx); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if st := e.state(t).State; st != "running" {
		t.Fatalf("o TTL não desliga durante a queda: %q", st)
	}

	// a reconciliação não marca como parado o que está num host que não responde
	if err := e.svc.Reconcile(e.ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.state(t).State; st != "running" {
		t.Fatalf("a reconciliação não pode marcar parado: %q", st)
	}

	// os jobs pulam o host e a rodada não falha
	disk := &scheduler.DiskDeps{DB: e.d, Apps: e.apps, Recipes: recipes.NewRepo(e.d), Alerts: e.al, Measure: e.router.DiskUsage}
	if err := scheduler.DiskJob(disk)(e.ctx); err != nil {
		t.Fatalf("a medição de disco pula o host indisponível: %v", err)
	}

	// o host volta: tudo volta ao normal sem ação manual
	_ = e.store.RecordStatus(e.ctx, e.rhost.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 << 30, MemAvailable: 14 << 30, DiskTotal: 200 << 30, DiskFree: 190 << 30})
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatalf("Stop com o host de volta: %v", err)
	}
	if st := e.state(t).State; st != "stopped" {
		t.Fatalf("estado = %q", st)
	}
}

// Um host declarado perdido: os ambientes dele aparecem como "perdidos", nada é recriado sozinho e, a pedido, o ambiente é
// recriado vazio em outro host, clonando de novo o repositório (FR-014a, SC-012).
func TestALostHostLeavesItsEnvironmentsLostUntilTheyAreRecreatedElsewhere(t *testing.T) {
	e := newHostsWSEnv(t)
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Recreate(e.ctx, e.org, e.admin.ID, e.app.ID); !errors.Is(err, workspaces.ErrNotLost) {
		t.Fatalf("só o ambiente de um host perdido pode ser recriado: %v", err)
	}

	if err := e.store.MarkLost(e.ctx, e.rhost.ID, "disco morto"); err != nil {
		t.Fatal(err)
	}
	if got := e.svc.DisplayState(e.ctx, e.app, e.state(t)); got != "lost" {
		t.Fatalf("estado exibido = %q", got)
	}
	_ = e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateAvailable)
	var lost *wshosts.LostError
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); !errors.As(err, &lost) {
		t.Fatalf("Open de ambiente perdido = %v", err)
	}
	if len(e.dock.started) != 0 {
		t.Fatal("nada é recriado sozinho em outro host")
	}

	// a pedido do admin do tenant: recria vazio e, no próximo start, o ambiente nasce no host que serve
	if err := e.svc.Recreate(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PlacementOf(e.ctx, e.app.ID); err == nil {
		t.Fatal("a colocação no host perdido deveria ter sumido")
	}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("Open depois de recriar: %v", err)
	}
	if _, ok := e.dock.started[e.app.ID]; !ok {
		t.Fatal("o ambiente deveria ter ligado no servidor local")
	}
	if p := e.placement(t); p.HostID != wshosts.LocalID {
		t.Fatalf("nova colocação = %+v", p)
	}
}
