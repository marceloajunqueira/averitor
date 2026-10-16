package integration

import (
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/workspaces"
)

func TestTTLStartsOnlyAfterLastWindowAndTerminalCounts(t *testing.T) {
	e := newWSEnv(t)
	ed, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	term, err := e.win.Open(e.ctx, e.ws.ID, e.admin.ID, workspaces.KindTerminal)
	if err != nil {
		t.Fatal(err)
	}
	// fechar o editor com o terminal aberto: o TTL não começa e o terminal não toma o bloqueio
	_ = e.win.Close(e.ctx, ed.WindowID, e.maria.ID, workspaces.ReasonUser)
	if e.state(t).TTLStartedAt != "" {
		t.Fatal("com o terminal aberto o TTL não pode começar")
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h == nil || h.UserID != e.maria.ID {
		t.Fatalf("o bloqueio segue com a carência da Maria: %+v", h)
	}
	e.advance(5 * time.Hour)
	e.heartbeatAll()
	if err := e.svc.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if e.state(t).State != apps.StateRunning {
		t.Fatal("ambiente com janela aberta e ativa não pode ser desligado")
	}

	// fechando o terminal, a contagem começa; antes do TTL nada acontece
	_ = e.win.Close(e.ctx, term, e.admin.ID, workspaces.ReasonUser)
	if e.state(t).TTLStartedAt == "" {
		t.Fatal("o TTL deve começar quando a última janela fecha")
	}
	e.advance(3*time.Hour + 59*time.Minute)
	_ = e.svc.Sweep(e.ctx)
	if e.state(t).State != apps.StateRunning {
		t.Fatal("antes do TTL o ambiente segue ligado")
	}

	// abrir de novo cancela a contagem
	e.advance(-2 * time.Hour)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if e.state(t).TTLStartedAt != "" {
		t.Fatal("abrir cancela a contagem do TTL")
	}
}

func TestTTLExpiryStopsEnvironment(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	_ = e.win.Close(e.ctx, res.WindowID, e.maria.ID, workspaces.ReasonUser)
	e.advance(4*time.Hour + time.Minute)
	if err := e.svc.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	ws := e.state(t)
	if ws.State != apps.StateStopped || len(e.dock.stops) != 1 {
		t.Fatalf("depois do TTL: %+v stops=%v", ws, e.dock.stops)
	}
}

func TestDisconnectedAndIdleWindowsAreTreatedAsClosed(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)

	// heartbeat em dia mantém a janela
	e.advance(30 * time.Second)
	if st, _ := e.win.Heartbeat(e.ctx, res.WindowID, e.maria.ID, false); !st.Open {
		t.Fatal("heartbeat deveria manter a janela")
	}
	_ = e.win.Sweep(e.ctx)
	if n, _ := e.win.OpenCount(e.ctx, e.ws.ID); n != 1 {
		t.Fatalf("janela viva foi fechada: %d", n)
	}

	// sem heartbeat por mais de 45 s: fechada por queda de conexão; carência e TTL começam
	e.advance(46 * time.Second)
	if err := e.win.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.win.Heartbeat(e.ctx, res.WindowID, e.maria.ID, false); st.Open || st.Reason != workspaces.ReasonDisconnect {
		t.Fatalf("janela após queda: %+v", st)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h == nil || h.GraceUntil.IsZero() {
		t.Fatalf("a carência deve começar: %+v", h)
	}
	if e.state(t).TTLStartedAt == "" {
		t.Fatal("o TTL deve começar")
	}

	// janela aberta e parada (heartbeat ok, sem atividade) além do limite de inatividade: fechada por inatividade
	res2, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	for i := 0; i < 5; i++ {
		e.advance(15 * time.Minute)
		_, _ = e.win.Heartbeat(e.ctx, res2.WindowID, e.maria.ID, false) // vivo, mas sem ação da pessoa
	}
	if err := e.win.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.win.Heartbeat(e.ctx, res2.WindowID, e.maria.ID, false); st.Open || st.Reason != workspaces.ReasonIdle {
		t.Fatalf("janela inativa: %+v", st)
	}

	// atividade real evita o fechamento
	res3, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	for i := 0; i < 5; i++ {
		e.advance(15 * time.Minute)
		_, _ = e.win.Heartbeat(e.ctx, res3.WindowID, e.maria.ID, true)
	}
	_ = e.win.Sweep(e.ctx)
	if st, _ := e.win.Heartbeat(e.ctx, res3.WindowID, e.maria.ID, false); !st.Open {
		t.Fatal("janela com atividade não pode ser fechada por inatividade")
	}
}

func TestHeartbeatOfAnotherUsersWindowIsRejected(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if _, err := e.win.Heartbeat(e.ctx, res.WindowID, e.joao.ID, true); err != workspaces.ErrWindowNotFound {
		t.Fatalf("err = %v", err)
	}
	if err := e.win.Close(e.ctx, res.WindowID, e.joao.ID, workspaces.ReasonUser); err != workspaces.ErrWindowNotFound {
		t.Fatalf("fechar janela alheia: %v", err)
	}
}

func TestReconcileAlignsDatabaseWithContainers(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	_ = res

	// contêiner sumiu (servidor reiniciado): o banco volta para "em pausa" e a sessão fecha
	delete(e.dock.running, e.app.ID)
	if err := e.svc.Reconcile(e.ctx); err != nil {
		t.Fatal(err)
	}
	if ws := e.state(t); ws.State != apps.StateStopped || ws.ContainerID != "" {
		t.Fatalf("após reconciliar sem contêiner: %+v", ws)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h != nil {
		t.Fatal("o bloqueio deve ser liberado")
	}

	// contêiner vivo sem registro no banco: o banco passa a "ligado" e o Averitor é reconectado à rede
	e.dock.running[e.app.ID] = true
	if err := e.svc.Reconcile(e.ctx); err != nil {
		t.Fatal(err)
	}
	if ws := e.state(t); ws.State != apps.StateRunning || ws.ContainerID != "ctr-"+e.app.ID {
		t.Fatalf("após reconciliar com contêiner: %+v", ws)
	}
	if len(e.dock.attached) == 0 {
		t.Fatal("o Averitor deve se reconectar à rede do ambiente")
	}
}
