package wshosts

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/runtime/docker"
)

// memRuntime é um HostRuntime mínimo: registra o que recebeu.
type memRuntime struct {
	HostRuntime
	name     string
	execs    []string
	stopped  []string
	ensured  []string
	checks   []string
	running  []docker.Running
	listErr  error
	listCall int
}

func (m *memRuntime) ExecOutput(_ context.Context, id, _ string, _ []string, _ []byte) (string, error) {
	m.execs = append(m.execs, id)
	return m.name, nil
}
func (m *memRuntime) Stop(_ context.Context, id string) error {
	m.stopped = append(m.stopped, id)
	return nil
}
func (m *memRuntime) EnsureDataDir(_ context.Context, id string) error {
	m.ensured = append(m.ensured, id)
	return nil
}
func (m *memRuntime) CheckImage(_ context.Context, ref string) error {
	m.checks = append(m.checks, ref)
	return nil
}
func (m *memRuntime) Reconcile(context.Context) ([]docker.Running, error) {
	m.listCall++
	return m.running, m.listErr
}

func routerEnv(t *testing.T) (*Router, *memRuntime, *memRuntime, *Host) {
	t.Helper()
	s := newStore(t)
	ctx := context.Background()
	_ = s.EnsureLocal(ctx)
	local, remote := &memRuntime{name: "local"}, &memRuntime{name: "remoto"}
	h := addHost(t, s, "vps-1", 16, 100)
	r := &Router{Store: s, Local: local, Dial: func(*Host) (HostRuntime, error) { return remote, nil }}
	return r, local, remote, h
}

func place(t *testing.T, r *Router, app, host string) {
	t.Helper()
	if _, err := r.Store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, running, placed_at, updated_at) VALUES ('t', ?, ?, 1, 'x', 'x')`, app, host); err != nil {
		t.Fatal(err)
	}
}

func TestRouterSendsEachCallToTheHostOfTheApp(t *testing.T) {
	r, local, remote, h := routerEnv(t)
	ctx := context.Background()
	place(t, r, "remoteapp1", h.ID)

	if out, _ := r.ExecOutput(ctx, "remoteapp1", "", []string{"x"}, nil); out != "remoto" {
		t.Fatalf("o app colocado vai ao host remoto: %q", out)
	}
	if out, _ := r.ExecOutput(ctx, "semcoloca1", "", []string{"x"}, nil); out != "local" {
		t.Fatalf("sem colocação é o servidor local: %q", out)
	}
	if len(local.execs) != 1 || len(remote.execs) != 1 {
		t.Fatalf("execs local=%v remoto=%v", local.execs, remote.execs)
	}
}

func TestRouterRefusesWithoutWaitingWhenTheHostIsUnavailableOrLost(t *testing.T) {
	r, _, remote, h := routerEnv(t)
	ctx := context.Background()
	place(t, r, "remoteapp1", h.ID)
	_, _ = r.Store.RecordFailure(ctx, h.ID, "caiu", 1)

	var un *HostUnavailableError
	if _, err := r.ExecOutput(ctx, "remoteapp1", "", []string{"x"}, nil); !errors.As(err, &un) {
		t.Fatalf("host indisponível = %v", err)
	}
	if err := r.PrepareWorkdir(ctx, "remoteapp1", "app"); !errors.As(err, &un) {
		t.Fatalf("PrepareWorkdir = %v", err)
	}
	if len(remote.execs) != 0 {
		t.Fatal("não deveria nem tentar o host marcado como indisponível")
	}
	// desligar ainda é tentado: o host pode ter voltado
	if err := r.Stop(ctx, "remoteapp1"); err != nil || len(remote.stopped) != 1 {
		t.Fatalf("Stop = %v %v", err, remote.stopped)
	}

	_ = r.Store.MarkLost(ctx, h.ID, "morreu")
	var lost *LostError
	if _, err := r.ExecOutput(ctx, "remoteapp1", "", []string{"x"}, nil); !errors.As(err, &lost) {
		t.Fatalf("host perdido = %v", err)
	}
	if err := r.Stop(ctx, "remoteapp1"); !errors.As(err, &lost) {
		t.Fatalf("Stop em host perdido = %v", err)
	}
}

func TestRouterReconcileKeepsTheEnvironmentsOfAnUnreachableHostRunning(t *testing.T) {
	r, local, remote, h := routerEnv(t)
	ctx := context.Background()
	place(t, r, "remoteapp1", h.ID)
	local.running = []docker.Running{{AppID: "localapp01", ContainerID: "c1", Running: true}}
	remote.running = []docker.Running{{AppID: "remoteapp1", ContainerID: "c2", Running: true}}

	got, err := r.Reconcile(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("Reconcile = %+v %v", got, err)
	}
	// a lista do host remoto é reaproveitada por poucos segundos (containerAlive chama Reconcile por ambiente)
	_, _ = r.Reconcile(ctx)
	if remote.listCall != 1 {
		t.Fatalf("o host remoto foi consultado %d vezes", remote.listCall)
	}

	// o host cai: o ambiente continua constando como ligado (nunca "parado"), e o outro segue normal
	_, _ = r.Store.RecordFailure(ctx, h.ID, "caiu", 1)
	got, err = r.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sawRemote bool
	for _, x := range got {
		if x.AppID == "remoteapp1" && x.Running {
			sawRemote = true
		}
	}
	if !sawRemote || len(got) != 2 {
		t.Fatalf("o ambiente do host indisponível deveria constar ligado: %+v", got)
	}

	// um erro do servidor local continua sendo erro, como hoje
	local.listErr = errors.New("docker fora")
	if _, err := r.Reconcile(ctx); err == nil {
		t.Fatal("erro do local deve propagar")
	}
}

func TestRouterDefersFolderAndImageToTheFirstStartOnlyWhenTheHostIsNotKnownYet(t *testing.T) {
	r, local, remote, h := routerEnv(t)
	ctx := context.Background()

	// com host remoto cadastrado, a criação do app não prepara nada (o host só é escolhido no start)
	if err := r.EnsureDataDir(ctx, "novoapp001"); err != nil || len(local.ensured) != 0 {
		t.Fatalf("deveria adiar: %v %v", err, local.ensured)
	}
	if err := r.CheckImage(ctx, "img"); err != nil || len(local.checks) != 0 {
		t.Fatalf("deveria adiar: %v %v", err, local.checks)
	}
	// já colocado: vai ao host dele
	place(t, r, "novoapp001", h.ID)
	if err := r.EnsureDataDir(ctx, "novoapp001"); err != nil || len(remote.ensured) != 1 {
		t.Fatalf("EnsureDataDir no host: %v %v", err, remote.ensured)
	}

	// sem host remoto (só o local), o comportamento é o de hoje: prepara na criação
	r2, local2, _, _ := routerEnv(t)
	_ = r2.Store.MarkLost(ctx, mustRemote(t, r2), "x")
	if err := r2.EnsureDataDir(ctx, "novoapp002"); err != nil || len(local2.ensured) != 1 {
		t.Fatalf("só o local: %v %v", err, local2.ensured)
	}
	if err := r2.CheckImage(ctx, "img"); err != nil || len(local2.checks) != 1 {
		t.Fatalf("só o local: %v %v", err, local2.checks)
	}
	// local desativado: também adia
	_ = r2.Store.SetState(ctx, LocalID, StateDisabled)
	if err := r2.EnsureDataDir(ctx, "novoapp003"); err != nil || len(local2.ensured) != 1 {
		t.Fatalf("local desativado deveria adiar: %v", local2.ensured)
	}
}

func mustRemote(t *testing.T, r *Router) string {
	t.Helper()
	list, _ := r.Store.List(context.Background())
	for _, h := range list {
		if h.Kind == KindRemote {
			return h.ID
		}
	}
	t.Fatal("sem host remoto")
	return ""
}

func TestRouterTransportIsOnlyForRemoteHosts(t *testing.T) {
	r, _, _, h := routerEnv(t)
	place(t, r, "remoteapp1", h.ID)
	if tr := r.Transport("localapp01"); tr != nil {
		t.Fatal("o servidor local fala direto pela rede do ambiente")
	}
	// o memRuntime não é um Transporter: sem transporte do agente também devolve nil, nunca um transporte errado
	if tr := r.Transport("remoteapp1"); tr != nil {
		t.Fatal("sem Transporter não há transporte")
	}
}
