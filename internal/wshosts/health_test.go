package wshosts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
)

type healthEnv struct {
	*Health
	clock   *time.Time
	alerts  *[]string
	remote  *agentRT
	host    *Host
	recover *int
}

func newHealth(t *testing.T) *healthEnv {
	t.Helper()
	svc, remote := svcEnv(t)
	now := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	clock := &now
	svc.Store.Now = func() time.Time { return *clock }
	ctx := context.Background()
	h, _, _ := svc.Create(ctx, "vps-1", "https://h1.example.com", 0, 0)
	if _, err := svc.SetState(ctx, h.ID, StateAvailable); err != nil {
		t.Fatal(err)
	}
	var alerts []string
	recovered := 0
	hl := &Health{
		Store: svc.Store, Router: svc.Router, Now: func() time.Time { return *clock },
		Alert:       func(_ context.Context, kind, _, _ string, _ map[string]any) { alerts = append(alerts, kind) },
		OnRecovered: func(context.Context, *Host) { recovered++ },
	}
	return &healthEnv{Health: hl, clock: clock, alerts: &alerts, remote: remote, host: h, recover: &recovered}
}

func (e *healthEnv) state(t *testing.T) *Host {
	t.Helper()
	h, err := e.Store.Get(context.Background(), e.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (e *healthEnv) tick() {
	_ = e.Run(context.Background())
	*e.clock = e.clock.Add(30 * time.Second)
}

func TestAHostIsUnavailableInUnderTwoMinutesAndComesBackByItself(t *testing.T) {
	e := newHealth(t)
	e.tick() // saudável
	if e.state(t).Display() != StateAvailable {
		t.Fatalf("estado = %s", e.state(t).Display())
	}
	down := *e.clock
	e.remote.err = &HostUnavailableError{Err: errors.New("conexão recusada")}
	var markedAfter time.Duration
	for i := 0; i < 10 && e.state(t).Display() != DisplayUnreachable; i++ {
		e.tick()
		if e.state(t).Display() == DisplayUnreachable {
			markedAfter = e.clock.Add(-30 * time.Second).Sub(down)
		}
	}
	h := e.state(t)
	if h.Display() != DisplayUnreachable || h.LastError != "conexão recusada" {
		t.Fatalf("depois das falhas: %s (%q)", h.Display(), h.LastError)
	}
	// 3 verificações de 30 s: a terceira acontece 60 s depois da primeira falha, bem dentro dos 2 minutos (FR-013)
	if markedAfter > 100*time.Second {
		t.Fatalf("marcado indisponível depois de %s", markedAfter)
	}
	count := 0
	for _, a := range *e.alerts {
		if a == "host_unavailable" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("alertas = %v (um só, quando o host fica indisponível)", *e.alerts)
	}

	// a primeira resposta boa devolve o host a disponível e dispara a reconciliação
	e.remote.err = nil
	*e.clock = e.clock.Add(5 * time.Minute) // passa qualquer recuo
	e.tick()
	if h := e.state(t); h.Display() != StateAvailable || h.UnreachableSince != "" || h.FailCount != 0 {
		t.Fatalf("depois de responder: %+v", h)
	}
	if *e.recover != 1 {
		t.Fatalf("a recuperação deveria disparar a reconciliação (%d)", *e.recover)
	}
}

func TestBackoffOnlyStartsAfterTheHostIsMarkedUnavailable(t *testing.T) {
	e := newHealth(t)
	e.remote.err = errors.New("falhou")
	calls := 0
	e.remote.HostRuntime = nil
	// conta as verificações pelo número de falhas gravadas
	for i := 1; i <= 3; i++ {
		_ = e.Run(context.Background())
		calls = e.state(t).FailCount
		if calls != i {
			t.Fatalf("a verificação %d deveria rodar (falhas=%d): sem recuo antes de indisponível", i, calls)
		}
		*e.clock = e.clock.Add(30 * time.Second)
	}
	if e.state(t).Display() != DisplayUnreachable {
		t.Fatal("3 falhas = indisponível")
	}
	// já indisponível: o recuo dobra (30 s, 60 s, 120 s), com teto de 2 minutos
	_ = e.Run(context.Background()) // 30 s depois da 3ª falha: a próxima tentativa ainda é no ritmo normal
	if got := e.state(t).FailCount; got != 4 {
		t.Fatalf("a primeira tentativa depois de indisponível vem no ritmo normal (falhas=%d)", got)
	}
	*e.clock = e.clock.Add(30 * time.Second)
	_ = e.Run(context.Background()) // agora o recuo é de 60 s: 30 s depois ainda não tenta
	if got := e.state(t).FailCount; got != 4 {
		t.Fatalf("dentro do recuo não deve tentar (falhas=%d)", got)
	}
	*e.clock = e.clock.Add(30 * time.Second)
	_ = e.Run(context.Background())
	if got := e.state(t).FailCount; got != 5 {
		t.Fatalf("passado o recuo tenta de novo (falhas=%d)", got)
	}
	if d := e.backoff(&Host{UnreachableSince: "x", FailCount: 50}); d != maxBackoff {
		t.Fatalf("teto do recuo = %s", d)
	}
}

func TestIncompatibleAgentVersionAlertsAndStopsNewPlacements(t *testing.T) {
	e := newHealth(t)
	e.remote.st.APIVersion = APIVersion + 7
	e.tick()
	h := e.state(t)
	if !h.Incompatible() || eligible(h) {
		t.Fatalf("o host incompatível não recebe ambientes novos: %+v", h)
	}
	found := false
	for _, a := range *e.alerts {
		found = found || a == "host_incompatible"
	}
	if !found {
		t.Fatalf("alertas = %v", *e.alerts)
	}
	// os ambientes ligados seguem: o host continua alcançável (não vira indisponível)
	if h.Display() == DisplayUnreachable {
		t.Fatal("versão incompatível não é indisponibilidade")
	}
	e.remote.st.APIVersion = APIVersion
	e.tick()
	if !eligible(e.state(t)) {
		t.Fatal("ao atualizar o agente o host volta a receber ambientes sozinho")
	}
}

func TestSafetyLimitAlertsButNeverTouchesRunningEnvironments(t *testing.T) {
	e := newHealth(t)
	e.remote.st.MemAvailable = 1 * gib // 15 de 16 GiB em uso: acima dos 90%
	if _, err := e.Store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, running, placed_at, updated_at) VALUES ('t', 'app00001a', ?, ?, 1, 'x', 'x')`, e.host.ID, 2*gib); err != nil {
		t.Fatal(err)
	}
	e.tick()
	found := false
	for _, a := range *e.alerts {
		found = found || a == "host_capacity"
	}
	if !found {
		t.Fatalf("deveria alertar o limite: %v", *e.alerts)
	}
	var running int
	_ = e.Store.DB.Read.QueryRow(`SELECT running FROM host_placements WHERE app_id = 'app00001a'`).Scan(&running)
	if running != 1 {
		t.Fatal("o limite nunca desliga um ambiente ligado")
	}
}

// reconRT devolve a lista de contêineres do host para a reconciliação.
type reconRT struct {
	agentRT
	list []docker.Running
}

func (r *reconRT) Reconcile(context.Context) ([]docker.Running, error) { return r.list, nil }

func TestReconcileFixesTheRegistryAndNeverRemovesAnything(t *testing.T) {
	e := newHealth(t)
	rr := &reconRT{agentRT: agentRT{st: goodStatus()}}
	e.Router.Dial = func(*Host) (HostRuntime, error) { return rr, nil }
	e.Router.remotes = nil // descarta o cliente guardado
	ctx := context.Background()
	ins := func(app string, running int, pending string) {
		t.Helper()
		var p any
		if pending != "" {
			p = pending
		}
		if _, err := e.Store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, running, pending_since, placed_at, updated_at) VALUES ('t', ?, ?, ?, ?, 'x', 'x')`, app, e.host.ID, running, p); err != nil {
			t.Fatal(err)
		}
	}
	old := e.clock.Add(-time.Hour).Format(time.RFC3339)
	ins("apprunning1", 1, "")  // registro diz ligado, contêiner ligado: nada muda
	ins("appgone0001", 1, "")  // registro diz ligado, não há contêiner: vira parado
	ins("appstarted1", 0, "")  // registro diz parado, contêiner ligado: vira ligado
	ins("apporphan01", 0, old) // reserva pendente antiga sem contêiner: liberada
	ins("appfresh001", 0, e.clock.Format(time.RFC3339))
	rr.list = []docker.Running{
		{AppID: "apprunning1", Running: true}, {AppID: "appstarted1", Running: true}, {AppID: "estranho001", Running: true},
	}
	if err := e.Reconcile(ctx, true, 0); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"apprunning1": 1, "appgone0001": 0, "appstarted1": 1, "apporphan01": 0, "appfresh001": 0}
	for app, w := range want {
		var run int
		var pending *string
		_ = e.Store.DB.Read.QueryRow(`SELECT running, pending_since FROM host_placements WHERE app_id = ?`, app).Scan(&run, &pending)
		if run != w {
			t.Errorf("%s: running=%d, esperava %d", app, run, w)
		}
		if app == "apporphan01" && pending != nil {
			t.Error("a reserva órfã deveria ser liberada")
		}
		if app == "appfresh001" && pending == nil {
			t.Error("a reserva pendente recente não pode ser tocada")
		}
	}
	var n int
	_ = e.Store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_placements`).Scan(&n)
	if n != 5 {
		t.Fatalf("a reconciliação nunca apaga colocações: %d", n)
	}

	// host indisponível ou perdido: não reconcilia (nada é alterado)
	_, _ = e.Store.RecordFailure(ctx, e.host.ID, "caiu", 1)
	rr.list = nil
	if err := e.Reconcile(ctx, true, 0); err != nil {
		t.Fatal(err)
	}
	var run int
	_ = e.Store.DB.Read.QueryRow(`SELECT running FROM host_placements WHERE app_id = 'apprunning1'`).Scan(&run)
	if run != 1 {
		t.Fatal("com o host indisponível nada pode ser marcado como parado")
	}
}

func TestBackfillIsIdempotentAndKeepsExistingPlacements(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	_ = s.EnsureLocal(ctx)
	in := []BackfillApp{{TenantID: "t1", AppID: "app00001a", MemBytes: 2 * gib, DiskBytes: 5 * gib, Running: true}, {TenantID: "t1", AppID: "app00002a", MemBytes: gib}}
	if err := s.Backfill(ctx, in); err != nil {
		t.Fatal(err)
	}
	// uma colocação que já existe (por exemplo, num host remoto) nunca é trocada
	h := &Host{Name: "r"}
	_ = s.Create(ctx, h)
	if _, err := s.DB.Write.Exec(`UPDATE host_placements SET host_id = ? WHERE app_id = 'app00002a'`, h.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Backfill(ctx, in); err != nil {
		t.Fatal(err)
	}
	p1, _ := s.PlacementOf(ctx, "app00001a")
	p2, _ := s.PlacementOf(ctx, "app00002a")
	if p1.HostID != LocalID || !p1.Running || p1.MemBytes != 2*gib || p2.HostID != h.ID {
		t.Fatalf("p1=%+v p2=%+v", p1, p2)
	}
	_ = agentwire.Version
}

// Uma colocação anterior à spec 006 (cpu_millis = 0) recebe a CPU efetiva no backfill da subida; a que já tem valor não muda.
func TestBackfillFillsTheReservedCPUOfOldPlacements(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	_ = s.EnsureLocal(ctx)
	if err := s.Backfill(ctx, []BackfillApp{{TenantID: "t1", AppID: "app00001a", MemBytes: gib}, {TenantID: "t1", AppID: "app00002a", MemBytes: gib, CPUMillis: 500}}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.PlacementOf(ctx, "app00001a"); p.CPUMillis != 0 {
		t.Fatalf("sem CPU informada fica 0: %d", p.CPUMillis)
	}
	if err := s.Backfill(ctx, []BackfillApp{{TenantID: "t1", AppID: "app00001a", MemBytes: gib, CPUMillis: 2000}, {TenantID: "t1", AppID: "app00002a", MemBytes: gib, CPUMillis: 9000}}); err != nil {
		t.Fatal(err)
	}
	p1, _ := s.PlacementOf(ctx, "app00001a")
	p2, _ := s.PlacementOf(ctx, "app00002a")
	if p1.CPUMillis != 2000 || p2.CPUMillis != 500 {
		t.Fatalf("cpu p1=%d (esperado 2000) p2=%d (esperado 500, já tinha valor)", p1.CPUMillis, p2.CPUMillis)
	}
}

func TestPlaceRecordsTheReservedCPUAndUpdatesItOnTheNextReservation(t *testing.T) {
	p, _ := newPlacer(t)
	ctx := context.Background()
	r := req("app00001")
	r.CPUMillis = 1500
	pl, err := p.Place(ctx, r)
	if err != nil || pl.CPUMillis != 1500 {
		t.Fatalf("Place = %+v %v", pl, err)
	}
	r.CPUMillis = 3000
	if _, err := p.Place(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got, _ := p.Store.PlacementOf(ctx, "app00001"); got.CPUMillis != 3000 {
		t.Fatalf("cpu = %d", got.CPUMillis)
	}
}
