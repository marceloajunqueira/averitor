package wshosts_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/wshosts"
)

type tmEnv struct {
	*moveEnv
	svc     *wshosts.TenantMoveService
	cancel  context.CancelFunc
	mu      sync.Mutex
	stopped []string
}

func (e *tmEnv) StopTenantEnvs(ctx context.Context, tenantID string) error {
	e.mu.Lock()
	e.stopped = append(e.stopped, tenantID)
	e.mu.Unlock()
	_, err := e.store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET running = 0, pending_since = NULL WHERE tenant_id = ?`, tenantID)
	return err
}

func (e *tmEnv) AppName(_ context.Context, _, appID string) string { return "nome-" + appID }

const (
	app1 = "moveapp001"
	app2 = "moveapp002"
)

func (e *tmEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.store.DB.Write.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *tmEnv) addTenant(id, host string) {
	e.exec(`INSERT INTO tenants (id, slug, name, state, created_at, host_id) VALUES (?, ?, ?, 'active', 't', ?)`, id, id+"slug", id, host)
}

func (e *tmEnv) place(tenant, appID, host string, running bool) {
	r := 0
	if running {
		r = 1
	}
	e.exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 'x', 'x')`, tenant, appID, host, g, 5*g, r)
}

// newTMEnv monta um tenant t1 no servidor a com dois apps (um ligado, backups nos dois) e o worker rodando.
func newTMEnv(t *testing.T) *tmEnv {
	t.Helper()
	m := newMoveEnv(t)
	e := &tmEnv{moveEnv: m}
	e.exec(`DELETE FROM host_placements`)
	e.addTenant("t1", m.a.ID)
	e.place("t1", app1, m.a.ID, true)
	e.place("t1", app2, m.a.ID, false)
	m.fa.Data[app1], m.fa.Data[app2] = m.tarData, m.tarData
	m.fa.BackupData[app1] = m.tarData
	_ = m.fa.BackupDataDir(context.Background(), app1, "b1.tar.gz")
	_ = m.fa.BackupDataDir(context.Background(), app2, "b2.tar.gz")
	e.svc = &wshosts.TenantMoveService{Store: m.store, Router: m.router, Env: e, Moves: m.svc, PollEvery: 10 * time.Millisecond, StopTimeout: 2 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	t.Cleanup(cancel)
	go e.svc.Run(ctx)
	return e
}

func (e *tmEnv) wait(tenant string, want ...string) *wshosts.TenantMove {
	e.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if mv, err := e.svc.Latest(context.Background(), tenant); err == nil {
			for _, w := range want {
				if mv.State == w {
					return mv
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	mv, _ := e.svc.Latest(context.Background(), tenant)
	e.t.Fatalf("a movimentação não chegou a %v: %+v", want, mv)
	return nil
}

func (e *tmEnv) tenantHost(tenant string) string {
	var h string
	if err := e.store.DB.Read.QueryRow(`SELECT COALESCE(host_id, '') FROM tenants WHERE id = ?`, tenant).Scan(&h); err != nil {
		e.t.Fatal(err)
	}
	return h
}

func (e *tmEnv) placementOf(appID string) (string, string, bool) {
	pl, err := e.store.PlacementOf(context.Background(), appID)
	if err != nil {
		e.t.Fatal(err)
	}
	return pl.HostID, pl.State, pl.Running
}

func TestTenantMovePreviewSummarizesAndExplainsRefusals(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	pv, err := e.svc.Preview(ctx, "t1", e.b.ID)
	if err != nil || !pv.OK {
		t.Fatalf("Preview = %+v %v", pv, err)
	}
	if pv.Apps != 2 || pv.Running != 1 || pv.BackupBytes != 2*1234 || pv.From.ID != e.a.ID || pv.To.ID != e.b.ID || pv.Position != 1 {
		t.Fatalf("resumo errado: %+v", pv)
	}

	check := func(to, reason string) {
		t.Helper()
		pv, err := e.svc.Preview(ctx, "t1", to)
		if err != nil || pv.OK || pv.Reason != reason {
			t.Fatalf("esperava recusa %q: %+v %v", reason, pv, err)
		}
	}
	check(e.a.ID, "same_host")

	_ = e.store.SetState(ctx, e.b.ID, wshosts.StateDisabled)
	check(e.b.ID, "dest_state")
	_ = e.store.SetState(ctx, e.b.ID, wshosts.StateAvailable)

	_ = e.store.RecordStatus(ctx, e.b.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 1 << 20, DiskFree: 100, ImageRef: "img", ImageDigest: "sha256:aa"})
	check(e.b.ID, "disk")
	_ = e.store.RecordStatus(ctx, e.b.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g, ImageRef: "img", ImageDigest: "sha256:aa"})

	e.exec(`UPDATE tenants SET state = 'removing' WHERE id = 't1'`)
	check(e.b.ID, "tenant_state")
	e.exec(`UPDATE tenants SET state = 'active' WHERE id = 't1'`)

	e.exec(`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES ('mx', 't1', ?, ?, 'awaiting_cleanup', 't')`, e.a.ID, e.b.ID)
	check(e.b.ID, "active_move")
}

func TestTenantMovePreviewRefusesDifferentArchitecturesOnlyWhenThereIsDataToCopy(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	info := func(arch string) wshosts.StatusInfo {
		return wshosts.StatusInfo{APIVersion: wshosts.APIVersion, Arch: arch, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g, ImageRef: "img", ImageDigest: "sha256:aa"}
	}
	_ = e.store.RecordStatus(ctx, e.a.ID, info("arm64"))
	_ = e.store.RecordStatus(ctx, e.b.ID, info("amd64"))
	pv, err := e.svc.Preview(ctx, "t1", e.b.ID)
	if err != nil || pv.OK || pv.Reason != "arch_mismatch" {
		t.Fatalf("esperava arch_mismatch: %+v %v", pv, err)
	}
	e.exec(`DELETE FROM host_placements WHERE tenant_id = 't1'`)
	if pv, err := e.svc.Preview(ctx, "t1", e.b.ID); err != nil || !pv.OK {
		t.Fatalf("sem dados para copiar a arquitetura não importa: %+v %v", pv, err)
	}
	e.exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES ('t1', ?, ?, ?, ?, 0, 'x', 'x')`, app1, e.a.ID, g, 5*g)
	_ = e.store.RecordStatus(ctx, e.b.ID, info("arm64"))
	if pv, err := e.svc.Preview(ctx, "t1", e.b.ID); err != nil || !pv.OK {
		t.Fatalf("mesma arquitetura deveria passar: %+v %v", pv, err)
	}
}

func TestTenantMoveCopiesEverythingSwitchesAtomicallyAndLeavesEnvsStopped(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	mv, err := e.svc.Start(ctx, "ana@acme.com", "t1", e.b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mv.AppsTotal != 2 || len(mv.Apps) != 2 {
		t.Fatalf("apps = %+v", mv)
	}
	done := e.wait("t1", wshosts.TMAwaiting, wshosts.TMFailed)
	if done.State != wshosts.TMAwaiting || done.AppsDone != 2 {
		t.Fatalf("estado final: %+v", done)
	}
	if len(e.stopped) != 1 {
		t.Fatalf("o tenant deveria ter os ambientes desligados antes: %v", e.stopped)
	}
	for _, id := range []string{app1, app2} {
		if !bytes.Equal(e.fb.Data[id], e.tarData) {
			t.Fatalf("a pasta de %s não chegou ao destino", id)
		}
		host, state, running := e.placementOf(id)
		if host != e.b.ID || state != "placed" || running {
			t.Fatalf("%s: host=%s state=%s running=%v (deveria estar no destino, desligado)", id, host, state, running)
		}
		if !bytes.Equal(e.fa.Data[id], e.tarData) {
			t.Fatalf("a origem não pode ser tocada antes da confirmação (%s)", id)
		}
	}
	if len(e.fb.BackupData[app1]) == 0 {
		t.Fatal("os backups deveriam ter ido junto")
	}
	if e.tenantHost("t1") != e.b.ID {
		t.Fatalf("tenants.host_id = %s", e.tenantHost("t1"))
	}
	var rows int
	_ = e.store.DB.Read.QueryRow(`SELECT COUNT(1) FROM host_moves WHERE tenant_move_id = ? AND state = 'awaiting_cleanup'`, done.ID).Scan(&rows)
	if rows != 2 {
		t.Fatalf("esperava 2 linhas de limpeza, há %d", rows)
	}
	if moving, _ := e.store.TenantMoving(ctx, "t1"); moving {
		t.Fatal("depois da troca o tenant não está mais em manutenção")
	}

	if err := e.svc.ConfirmCleanup(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.fa.Data[app1]; ok {
		t.Fatal("a pasta antiga deveria ter sido apagada")
	}
	if _, ok := e.fa.Backups[app1]; ok {
		t.Fatal("os backups antigos deveriam ter sido apagados")
	}
	if _, ok := e.fb.Data[app1]; !ok {
		t.Fatal("o destino não pode ser apagado")
	}
	if mv, _ := e.svc.Latest(ctx, "t1"); mv.State != wshosts.TMDone {
		t.Fatalf("estado = %s", mv.State)
	}
	if err := e.svc.ConfirmCleanup(ctx, "t1"); err == nil {
		t.Fatal("sem nada esperando, a confirmação deveria ser recusada")
	}
}

func TestTenantMoveCleanupSkipsAnAppWhosePlacementMovedOn(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait("t1", wshosts.TMAwaiting)
	e.exec(`UPDATE host_placements SET host_id = ? WHERE app_id = ?`, e.a.ID, app1) // a pasta da origem voltou a ser a viva
	if err := e.svc.ConfirmCleanup(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.fa.Data[app1]; !ok {
		t.Fatal("a pasta da origem é a viva e não pode ser apagada")
	}
	if _, ok := e.fa.Data[app2]; ok {
		t.Fatal("o outro app seguia no destino: a origem dele deveria sair")
	}
}

func TestTenantMoveRunsOneAtATimeWithPositions(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	e.addTenant("t2", e.a.ID)
	e.place("t2", "moveapp003", e.a.ID, false)
	e.fa.Data["moveapp003"] = e.tarData

	gate := make(chan struct{})
	e.fa.BlockExport = gate
	first, err := e.svc.Start(ctx, "ana", "t1", e.b.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.wait("t1", wshosts.TMCopying)
	second, err := e.svc.Start(ctx, "ana", "t2", e.b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.State != wshosts.TMQueued || second.Position != 2 {
		t.Fatalf("a segunda deveria esperar na posição 2: %+v", second)
	}
	list, _ := e.svc.List(ctx)
	if len(list) != 2 || list[0].ID != first.ID {
		t.Fatalf("a fila deveria listar a ativa primeiro: %+v", list)
	}
	if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err == nil {
		t.Fatal("o mesmo tenant não pode ter duas movimentações")
	}
	if moving, _ := e.store.TenantMoving(ctx, "t2"); !moving {
		t.Fatal("enfileirado já é manutenção")
	}
	close(gate)
	e.wait("t1", wshosts.TMAwaiting)
	e.wait("t2", wshosts.TMAwaiting)
}

func TestTenantMoveFailureOnTheSecondAppRemovesTheFirstFromTheDestination(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	delete(e.fa.Data, app2) // a leitura do segundo app falha
	if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	mv := e.wait("t1", wshosts.TMFailed, wshosts.TMAwaiting)
	if mv.State != wshosts.TMFailed || mv.Error == "" {
		t.Fatalf("deveria falhar com motivo: %+v", mv)
	}
	if _, ok := e.fb.Data[app1]; ok {
		t.Fatal("o app já copiado deveria ter saído do destino")
	}
	if len(e.fb.BackupData[app1]) != 0 || len(e.fb.Backups[app1]) != 0 {
		t.Fatal("os backups copiados também")
	}
	for _, id := range []string{app1, app2} {
		host, state, _ := e.placementOf(id)
		if host != e.a.ID || state != "placed" {
			t.Fatalf("%s deveria seguir na origem, normal: %s %s", id, host, state)
		}
	}
	if e.tenantHost("t1") != e.a.ID {
		t.Fatal("o servidor do tenant não pode mudar")
	}
	if _, ok := e.fa.Data[app1]; !ok {
		t.Fatal("a origem não pode ser tocada")
	}
	if moving, _ := e.store.TenantMoving(ctx, "t1"); moving {
		t.Fatal("a manutenção deveria ter terminado")
	}
}

func TestTenantMoveCancelWhileQueuedAndWhileCopying(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	e.addTenant("t2", e.a.ID)
	e.place("t2", "moveapp003", e.a.ID, false)
	e.fa.Data["moveapp003"] = e.tarData

	gate := make(chan struct{})
	e.fa.BlockExport = gate
	if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait("t1", wshosts.TMCopying)
	if _, err := e.svc.Start(ctx, "ana", "t2", e.b.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Cancel(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	if mv := e.wait("t2", wshosts.TMCanceled); mv.State != wshosts.TMCanceled {
		t.Fatal("a da fila deveria ser cancelada direto")
	}

	if err := e.svc.Cancel(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	e.wait("t1", wshosts.TMCanceled)
	if _, ok := e.fb.Data[app1]; ok {
		t.Fatal("nada deveria ficar no destino")
	}
	if host, state, _ := e.placementOf(app1); host != e.a.ID || state != "placed" {
		t.Fatalf("%s %s", host, state)
	}
	if err := e.svc.Cancel(ctx, "t1"); err == nil {
		t.Fatal("já encerrada: não há o que cancelar")
	}
}

func TestTenantMoveWithoutProgressIsCancelledAsStalled(t *testing.T) {
	e := newTMEnv(t)
	e.svc.StallTimeout = 150 * time.Millisecond
	e.fa.BlockExport = make(chan struct{}) // nunca abre
	if _, err := e.svc.Start(context.Background(), "ana", "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	mv := e.wait("t1", wshosts.TMFailed, wshosts.TMCanceled)
	if mv.State != wshosts.TMFailed || !strings.Contains(mv.Error, "travada") {
		t.Fatalf("deveria falhar como travada: %+v", mv)
	}
	if host, state, _ := e.placementOf(app1); host != e.a.ID || state != "placed" {
		t.Fatalf("%s %s", host, state)
	}
}

func TestTenantMoveRecoverClosesInterruptedMovesAndCleansTheDestination(t *testing.T) {
	m := newMoveEnv(t)
	e := &tmEnv{moveEnv: m}
	ctx := context.Background()
	e.exec(`DELETE FROM host_placements`)
	e.addTenant("t1", m.a.ID)
	e.exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, state, placed_at, updated_at) VALUES ('t1', ?, ?, ?, ?, 0, 'moving', 'x', 'x')`, app1, m.a.ID, g, 5*g)
	e.exec(`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES ('mv1', 't1', ?, ?, 'copying', 't')`, m.a.ID, m.b.ID)
	e.exec(`INSERT INTO tenant_move_apps (move_id, app_id, from_host, state) VALUES ('mv1', ?, ?, 'copied')`, app1, m.a.ID)
	m.fb.Data[app1] = m.tarData // o que a cópia gravou no destino
	svc := &wshosts.TenantMoveService{Store: m.store, Router: m.router}
	if err := svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	mv, err := svc.Get(ctx, "mv1")
	if err != nil || mv.State != wshosts.TMFailed {
		t.Fatalf("%+v %v", mv, err)
	}
	if _, ok := m.fb.Data[app1]; ok {
		t.Fatal("o destino deveria ter sido limpo")
	}
	if _, state, _ := e.placementOf(app1); state != "placed" {
		t.Fatalf("a manutenção deveria ter terminado: %s", state)
	}
}

func TestTenantMoveOfAnEmptyTenantOnlySwitchesTheServer(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	e.addTenant("t3", e.a.ID)
	mv, err := e.svc.Start(ctx, "ana", "t3", e.b.ID)
	if err != nil || mv.AppsTotal != 0 {
		t.Fatalf("%+v %v", mv, err)
	}
	e.wait("t3", wshosts.TMAwaiting)
	if e.tenantHost("t3") != e.b.ID {
		t.Fatal("o servidor deveria ter mudado")
	}
	if err := e.svc.ConfirmCleanup(ctx, "t3"); err != nil {
		t.Fatal(err)
	}
}

func TestTenantMoveCopiesEachAppFromWhereItIsAndSkipsThoseAlreadyAtTheDestination(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	// app2 mora no servidor local e um terceiro app já está no destino
	e.exec(`UPDATE host_placements SET host_id = ? WHERE app_id = ?`, wshosts.LocalID, app2)
	e.local.Data[app2] = e.tarData
	delete(e.fa.Data, app2)
	e.place("t1", "moveapp003", e.b.ID, false)
	e.fb.Data["moveapp003"] = []byte("ja-estava-aqui")

	pv, err := e.svc.Preview(ctx, "t1", e.b.ID)
	if err != nil || !pv.OK || len(pv.Misplaced) != 1 || pv.Misplaced[0].AppID != app2 {
		t.Fatalf("a prévia deveria listar o app que está fora do servidor do tenant e do destino: %+v %v", pv, err)
	}
	mv, err := e.svc.Start(ctx, "ana", "t1", e.b.ID)
	if err != nil || mv.AppsTotal != 2 {
		t.Fatalf("só os apps fora do destino são copiados: %+v %v", mv, err)
	}
	e.wait("t1", wshosts.TMAwaiting)
	for _, id := range []string{app1, app2, "moveapp003"} {
		if host, state, _ := e.placementOf(id); host != e.b.ID || state != "placed" {
			t.Fatalf("%s: %s %s", id, host, state)
		}
	}
	if !bytes.Equal(e.fb.Data[app2], e.tarData) {
		t.Fatal("app2 deveria ter sido copiado do servidor local")
	}
	if string(e.fb.Data["moveapp003"]) != "ja-estava-aqui" {
		t.Fatal("o app que já estava no destino não pode ser tocado")
	}
	if err := e.svc.ConfirmCleanup(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.local.Data[app2]; ok {
		t.Fatal("a pasta antiga no servidor local deveria sair")
	}
	if string(e.fb.Data["moveapp003"]) != "ja-estava-aqui" {
		t.Fatal("a limpeza não pode apagar o app que já estava no destino")
	}
}

func TestTenantReassignOnlyWhenTheCurrentServerIsLost(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	var refused *wshosts.MoveRefusedError
	if err := e.svc.Reassign(ctx, "t1", e.b.ID); !errors.As(err, &refused) {
		t.Fatalf("com o servidor vivo deveria recusar: %v", err)
	}
	if err := e.store.MarkLost(ctx, e.a.ID, "disco morto"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reassign(ctx, "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	if e.tenantHost("t1") != e.b.ID {
		t.Fatal("o servidor do tenant deveria ter mudado")
	}
	if _, err := e.store.PlacementOf(ctx, app1); err == nil {
		t.Fatal("as colocações antigas deveriam ter sido esquecidas")
	}
}

func TestAServerThatTookPartInATenantMoveCanBeRemovedOnceItIsEmpty(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait("t1", wshosts.TMAwaiting)
	if err := e.svc.ConfirmCleanup(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Delete(ctx, e.a.ID); err != nil {
		t.Fatalf("o histórico de movimentações não pode impedir a remoção do servidor vazio: %v", err)
	}
	var n int
	_ = e.store.DB.Read.QueryRow(`SELECT COUNT(1) FROM tenant_moves WHERE from_host = ?`, e.a.ID).Scan(&n)
	if n != 0 {
		t.Fatal("o histórico do servidor removido deveria sair junto")
	}
	// o destino ainda hospeda o tenant: continua protegido
	if err := e.store.Delete(ctx, e.b.ID); !errors.Is(err, wshosts.ErrHasPlacements) && !errors.Is(err, wshosts.ErrHasTenants) {
		t.Fatalf("servidor com tenant não sai: %v", err)
	}
}

func TestAServerInvolvedInAnActiveTenantMoveCannotBeRemoved(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	e.addTenant("t9", e.a.ID) // sem ambientes: só a movimentação aponta para o servidor
	e.exec(`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES ('mq', 't9', ?, ?, 'copying', 't')`, e.a.ID, e.b.ID)
	e.exec(`DELETE FROM host_placements`)
	e.exec(`UPDATE tenants SET host_id = ? WHERE 1 = 1`, e.b.ID)
	if err := e.store.Delete(ctx, e.a.ID); !errors.Is(err, wshosts.ErrHasTenants) {
		t.Fatalf("movimentação ativa: %v", err)
	}
}

func TestCancelRightAfterTheWorkerClaimsTheMoveStillCancelsAndNeverResurrectsIt(t *testing.T) {
	e := newTMEnv(t)
	ctx := context.Background()
	gate := make(chan struct{})
	e.fa.BlockExport = gate
	for i := 0; i < 20; i++ { // várias rodadas para cair na janela entre pegar a movimentação e registrar o cancelamento
		e.exec(`DELETE FROM tenant_move_apps`)
		e.exec(`DELETE FROM tenant_moves`)
		e.exec(`UPDATE host_placements SET state = 'placed'`)
		if _, err := e.svc.Start(ctx, "ana", "t1", e.b.ID); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.Cancel(ctx, "t1"); err != nil {
			t.Fatal(err)
		}
		mv := e.wait("t1", wshosts.TMCanceled, wshosts.TMFailed, wshosts.TMAwaiting)
		if mv.State != wshosts.TMCanceled {
			t.Fatalf("rodada %d: o cancelamento deveria valer, ficou %s (%s)", i, mv.State, mv.Error)
		}
		time.Sleep(5 * time.Millisecond)
		if after, _ := e.svc.Latest(ctx, "t1"); after.State != wshosts.TMCanceled {
			t.Fatalf("rodada %d: a movimentação ressuscitou como %s", i, after.State)
		}
		if e.tenantHost("t1") != e.a.ID {
			t.Fatalf("rodada %d: o servidor do tenant não pode mudar", i)
		}
	}
	close(gate)
}
