package wshosts_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const g = int64(1) << 30

type moveEnv struct {
	t       *testing.T
	svc     *wshosts.MoveService
	store   *wshosts.Store
	a, b    *wshosts.Host
	fa, fb  *wshoststest.Fake
	local   *wshoststest.Fake
	router  *wshosts.Router
	stopped bool
	busy    bool
	tarData []byte
}

func (e *moveEnv) Stopped(context.Context, string, string) (bool, error) { return e.stopped, nil }
func (e *moveEnv) BackupBusy(string) bool                                { return e.busy }

const app = "moveapp001"

func tarOf() []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i, body := range []string{"codigo", "mais codigo", "dados"} {
		name := string(rune('a'+i)) + ".txt"
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	return buf.Bytes()
}

func newMoveEnv(t *testing.T) *moveEnv {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(ctx)
	fa, fb := wshoststest.New(), wshoststest.New()
	rts := map[string]wshosts.HostRuntime{}
	local := wshoststest.New()
	router := &wshosts.Router{Store: store, Local: local, Dial: func(h *wshosts.Host) (wshosts.HostRuntime, error) { return rts[h.Name], nil }}
	mk := func(name string, f *wshoststest.Fake) *wshosts.Host {
		h := &wshosts.Host{Name: name}
		if err := store.Create(ctx, h); err != nil {
			t.Fatal(err)
		}
		_ = store.SetState(ctx, h.ID, wshosts.StateAvailable)
		_ = store.RecordStatus(ctx, h.ID, wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g, ImageRef: "img", ImageDigest: "sha256:aa"})
		rts[name] = f
		return h
	}
	e := &moveEnv{t: t, store: store, fa: fa, fb: fb, local: local, router: router, stopped: true, tarData: tarOf()}
	e.a, e.b = mk("a", fa), mk("b", fb)
	if _, err := plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, running, placed_at, updated_at) VALUES ('t1', ?, ?, ?, ?, 0, 'x', 'x')`, app, e.a.ID, g, 5*g); err != nil {
		t.Fatal(err)
	}
	fa.Data[app] = e.tarData
	e.svc = &wshosts.MoveService{Store: store, Router: router, Env: e, Ctx: ctx}
	return e
}

func (e *moveEnv) wait(want ...string) *wshosts.MoveView {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mv, err := e.svc.Latest(context.Background(), app)
		if err == nil {
			for _, w := range want {
				if mv.State == w {
					return mv
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	mv, _ := e.svc.Latest(context.Background(), app)
	e.t.Fatalf("o movimento não chegou a %v: %+v", want, mv)
	return nil
}

func (e *moveEnv) hostOf() (string, string) {
	pl, err := e.store.PlacementOf(context.Background(), app)
	if err != nil {
		e.t.Fatal(err)
	}
	return pl.HostID, pl.State
}

func TestMovingCopiesVerifiesSwitchesTheHostAndOnlyDeletesTheOldCopyAfterConfirmation(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	mv, err := e.svc.Start(ctx, "ana@acme.com", app, e.b.ID)
	// a cópia roda em segundo plano e, com o Docker falso, pode terminar antes de Start devolver a leitura
	if err != nil || (mv.State != wshosts.MoveCopying && mv.State != wshosts.MoveVerifying && mv.State != wshosts.MoveAwaitingCleanup) {
		t.Fatalf("Start = %+v %v", mv, err)
	}
	done := e.wait(wshosts.MoveAwaitingCleanup)
	if done.Files != 3 || done.Bytes != int64(len("codigo")+len("mais codigo")+len("dados")) || done.CopiedBytes != done.Bytes {
		t.Fatalf("manifesto = %+v", done)
	}
	if !bytes.Equal(e.fb.Data[app], e.tarData) {
		t.Fatal("o destino deveria ter o mesmo conteúdo")
	}
	if host, state := e.hostOf(); host != e.b.ID || state != "placed" {
		t.Fatalf("o ambiente passou ao destino: %s %s", host, state)
	}
	// a cópia antiga continua até a confirmação explícita
	if len(e.fa.Data[app]) == 0 {
		t.Fatal("a origem não pode ser apagada antes da confirmação")
	}
	if err := e.svc.ConfirmCleanup(ctx, app); err != nil {
		t.Fatal(err)
	}
	if len(e.fa.Data[app]) != 0 {
		t.Fatal("depois de confirmar, a cópia antiga é apagada")
	}
	if mv, _ := e.svc.Latest(ctx, app); mv.State != wshosts.MoveDone {
		t.Fatalf("estado = %s", mv.State)
	}
	if err := e.svc.ConfirmCleanup(ctx, app); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Fatalf("confirmar de novo = %v", err)
	}
}

func TestMovingIsRefusedWhenItWouldBeUnsafe(t *testing.T) {
	ctx := context.Background()
	noImage := wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g}
	noSpace := wshosts.StatusInfo{APIVersion: wshosts.APIVersion, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 10 * g, ImageDigest: "x"}
	for name, setup := range map[string]func(e *moveEnv){
		"ambiente ligado (placement)": func(e *moveEnv) {
			_, _ = e.store.DB.Write.Exec(`UPDATE host_placements SET running = 1 WHERE app_id = ?`, app)
		},
		"ambiente ligado (serviço)": func(e *moveEnv) { e.stopped = false },
		"backup em andamento":       func(e *moveEnv) { e.busy = true },
		"destino desativado":        func(e *moveEnv) { _ = e.store.SetState(ctx, e.b.ID, wshosts.StateDisabled) },
		"destino em esvaziamento":   func(e *moveEnv) { _ = e.store.SetState(ctx, e.b.ID, wshosts.StateDraining) },
		"destino indisponível":      func(e *moveEnv) { _, _ = e.store.RecordFailure(ctx, e.b.ID, "caiu", 1) },
		"destino sem a imagem":      func(e *moveEnv) { _ = e.store.RecordStatus(ctx, e.b.ID, noImage) },
		"destino sem espaço":        func(e *moveEnv) { _ = e.store.RecordStatus(ctx, e.b.ID, noSpace) },
		"origem perdida":            func(e *moveEnv) { _ = e.store.MarkLost(ctx, e.a.ID, "morreu") },
	} {
		e := newMoveEnv(t)
		setup(e)
		_, err := e.svc.Start(ctx, "ana", app, e.b.ID)
		var un *wshosts.HostUnavailableError
		if !errors.Is(err, wshosts.ErrMoveRefused) && !errors.As(err, &un) {
			t.Errorf("%s: deveria ser recusado, veio %v", name, err)
		}
		if _, state := e.hostOf(); state == "moving" {
			t.Errorf("%s: nada deve mudar", name)
		}
	}
	e := newMoveEnv(t)
	if _, err := e.svc.Start(ctx, "ana", app, e.a.ID); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Errorf("para o mesmo servidor = %v", err)
	}
	if _, err := e.svc.Start(ctx, "ana", "semcoloca1", e.b.ID); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Errorf("ambiente sem pasta = %v", err)
	}
}

func TestMovingDataBetweenDifferentArchitecturesIsRefusedButTheSameOneIsAllowed(t *testing.T) {
	ctx := context.Background()
	info := func(arch string) wshosts.StatusInfo {
		return wshosts.StatusInfo{APIVersion: wshosts.APIVersion, Arch: arch, MemTotal: 16 * g, MemAvailable: 14 * g, DiskTotal: 200 * g, DiskFree: 190 * g, ImageRef: "img", ImageDigest: "sha256:aa"}
	}
	e := newMoveEnv(t)
	_ = e.store.RecordStatus(ctx, e.a.ID, info("arm64"))
	_ = e.store.RecordStatus(ctx, e.b.ID, info("amd64"))
	_, err := e.svc.Start(ctx, "ana", app, e.b.ID)
	var mr *wshosts.MoveRefusedError
	if !errors.As(err, &mr) || !strings.Contains(mr.Reason, "arquitetura") {
		t.Fatalf("deveria recusar por arquitetura, veio %v", err)
	}
	if _, state := e.hostOf(); state == "moving" {
		t.Fatal("nada deve mudar")
	}
	_ = e.store.RecordStatus(ctx, e.b.ID, info("arm64"))
	if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); err != nil {
		t.Fatalf("mesma arquitetura deveria mover: %v", err)
	}
	e.wait(wshosts.MoveAwaitingCleanup)
}

func TestOnlyOneMoveAtATimeAndAMovingEnvironmentCannotStart(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	block := make(chan struct{})
	e.fa.BlockExport = block
	if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Fatalf("segundo movimento do mesmo ambiente = %v", err)
	}
	// durante a cópia o ambiente não liga (a pasta está sendo copiada)
	placer := &wshosts.Placer{Store: e.store}
	_, err := placer.Place(ctx, wshosts.PlaceRequest{TenantID: "t1", AppID: app, MemBytes: g, DiskBytes: g})
	var moving *wshosts.MovingError
	if !errors.As(err, &moving) {
		t.Fatalf("Place durante o movimento = %v", err)
	}
	close(block)
	e.wait(wshosts.MoveAwaitingCleanup)
}

func TestAFailedOrInterruptedMoveLeavesTheOriginalIntact(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(e *moveEnv){
		"falha ao ler a origem":   func(e *moveEnv) { e.fa.ExportErr = errors.New("disco ilegível") },
		"falha ao gravar destino": func(e *moveEnv) { e.fb.ImportErr = errors.New("sem espaço") },
		"conferência diverge":     func(e *moveEnv) { e.fb.WrongManifest = true },
	}
	for name, setup := range cases {
		e := newMoveEnv(t)
		setup(e)
		if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); err != nil {
			t.Fatal(err)
		}
		mv := e.wait(wshosts.MoveFailed)
		if mv.Error == "" {
			t.Errorf("%s: o motivo deve ser registrado", name)
		}
		if host, state := e.hostOf(); host != e.a.ID || state != "placed" {
			t.Errorf("%s: o ambiente fica no host original (%s %s)", name, host, state)
		}
		if !bytes.Equal(e.fa.Data[app], e.tarData) {
			t.Errorf("%s: a origem tem de ficar intacta", name)
		}
		if len(e.fb.Data[app]) != 0 || len(e.fb.Staged[app]) != 0 {
			t.Errorf("%s: não pode sobrar nada no destino (dados=%d preparo=%d)", name, len(e.fb.Data[app]), len(e.fb.Staged[app]))
		}
		// e dá para tentar de novo
		e.fa.ExportErr, e.fb.ImportErr, e.fb.WrongManifest = nil, nil, false
		if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); err != nil {
			t.Errorf("%s: nova tentativa: %v", name, err)
			continue
		}
		e.wait(wshosts.MoveAwaitingCleanup)
	}
}

func TestCancelingAMoveKeepsTheOriginalAndRecoverClosesInterruptedOnes(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	e.fa.BlockExport = make(chan struct{})
	if _, err := e.svc.Start(ctx, "ana", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Cancel(ctx, app); err != nil {
		t.Fatal(err)
	}
	e.wait(wshosts.MoveCanceled)
	if host, state := e.hostOf(); host != e.a.ID || state != "placed" || !bytes.Equal(e.fa.Data[app], e.tarData) {
		t.Fatalf("depois de cancelar: %s %s", host, state)
	}
	if err := e.svc.Cancel(ctx, app); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Fatalf("cancelar sem movimento = %v", err)
	}

	// a central reiniciou no meio: o movimento vira "failed" e o ambiente volta ao normal, na origem
	_, _ = e.store.DB.Write.Exec(`INSERT INTO host_moves (id, tenant_id, app_id, from_host, to_host, state, started_at) VALUES ('m9', 't1', ?, ?, ?, 'copying', 'zzz')`, app, e.a.ID, e.b.ID)
	_, _ = e.store.DB.Write.Exec(`UPDATE host_placements SET state = 'moving' WHERE app_id = ?`, app)
	if err := e.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	mv, _ := e.svc.Latest(ctx, app)
	if mv.State != wshosts.MoveFailed || mv.Error != "interrompido" {
		t.Fatalf("movimento = %+v", mv)
	}
	if host, state := e.hostOf(); host != e.a.ID || state != "placed" {
		t.Fatalf("depois de recuperar: %s %s", host, state)
	}
}

func TestAMoveIsRefusedWhileAnOldCopyAwaitsCleanup(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait(wshosts.MoveAwaitingCleanup)
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.a.ID); !errors.Is(err, wshosts.ErrMoveRefused) {
		t.Fatalf("mover de volta com a cópia antiga pendente = %v", err)
	}
	if err := e.svc.ConfirmCleanup(ctx, app); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.a.ID); err != nil {
		t.Fatalf("depois da limpeza o movimento volta a ser possível: %v", err)
	}
}

func TestConfirmingCleanupNeverDeletesDataWhenThePlacementMovedOn(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait(wshosts.MoveAwaitingCleanup)
	// o destino foi perdido e o ambiente recriado vazio no host de origem: a pasta de lá agora é a viva
	if _, err := e.store.DB.Write.Exec(`UPDATE host_placements SET host_id = ? WHERE app_id = ?`, e.a.ID, app); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ConfirmCleanup(ctx, app); err != nil {
		t.Fatal(err)
	}
	if len(e.fa.Data[app]) == 0 {
		t.Fatal("a pasta da origem, agora a viva, foi apagada")
	}
	if mv, _ := e.svc.Latest(ctx, app); mv.State != wshosts.MoveDone {
		t.Fatalf("estado = %s", mv.State)
	}
}

func TestRemovingTheAppAlsoCleansTheOldCopyAndBackups(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	e.wait(wshosts.MoveAwaitingCleanup)
	if err := e.svc.CleanupPending(ctx, app); err != nil {
		t.Fatal(err)
	}
	if len(e.fa.Data[app]) != 0 {
		t.Fatal("a cópia antiga deveria ter sido apagada junto com o app")
	}
	if mv, _ := e.svc.Latest(ctx, app); mv.State != wshosts.MoveDone {
		t.Fatalf("estado = %s", mv.State)
	}
}

func TestBackupsAndRemovalAreRefusedWhileTheFolderIsBeingCopied(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	if _, err := e.store.DB.Write.Exec(`UPDATE host_placements SET state = 'moving' WHERE app_id = ?`, app); err != nil {
		t.Fatal(err)
	}
	r := e.svc.Router
	for name, err := range map[string]error{
		"restore": r.RestoreDataDir(ctx, app, "x.tar.gz"),
		"backup":  r.BackupDataDir(ctx, app, "x.tar.gz"),
		"rmbkp":   r.RemoveBackup(ctx, app, "x.tar.gz"),
		"rmall":   r.RemoveAllBackups(ctx, app),
		"rmdata":  r.RemoveDataDir(ctx, app),
	} {
		if !errors.Is(err, wshosts.ErrMoveRefused) {
			t.Errorf("%s durante o movimento = %v", name, err)
		}
	}
	if len(e.fa.Data[app]) == 0 {
		t.Fatal("nada pode ter sido apagado")
	}
}

// A movimentação por ambiente também leva os backups (antes só a pasta de dados), então a limpeza da cópia antiga não os perde.
func TestMovingAnAppAlsoCopiesItsBackups(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "2026-10-27.tar.gz", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4})
	_, _ = tw.Write([]byte("abcd"))
	_ = tw.Close()
	e.fa.BackupData = map[string][]byte{app: buf.Bytes()}
	if _, err := e.svc.Start(ctx, "ana@acme.com", app, e.b.ID); err != nil {
		t.Fatal(err)
	}
	done := e.wait(wshosts.MoveAwaitingCleanup)
	if done.Bytes != int64(len("codigo")+len("mais codigo")+len("dados")+4) {
		t.Fatalf("os bytes devem somar dados e backups: %d", done.Bytes)
	}
	if !bytes.Equal(e.fb.BackupData[app], buf.Bytes()) {
		t.Fatal("os backups deveriam estar no destino")
	}
	if len(e.fa.BackupData[app]) == 0 {
		t.Fatal("a origem só perde os backups depois da confirmação")
	}
}

// oldAgent é um agente anterior à 006: não anuncia `copy-kind`.
type oldAgent struct{ *wshoststest.Fake }

func (oldAgent) SupportsCopyKind(context.Context) (bool, error) { return false, nil }

func TestMovingAnEnvironmentIsRefusedWhenAnAgentCannotCopyBackups(t *testing.T) {
	e := newMoveEnv(t)
	e.router.Dial = func(h *wshosts.Host) (wshosts.HostRuntime, error) {
		if h.Name == "b" {
			return oldAgent{e.fb}, nil
		}
		return e.fa, nil
	}
	_, err := e.svc.Start(context.Background(), "ana", app, e.b.ID)
	var mr *wshosts.MoveRefusedError
	if !errors.As(err, &mr) || mr.Reason != "agent_outdated" {
		t.Fatalf("agente antigo no destino: %v", err)
	}
	if got, _ := e.fb.ExportData, 0; got == nil {
		t.Fatal("sanidade")
	}
	if host, state := e.hostOf(); host != e.a.ID || state != "placed" {
		t.Fatalf("nada pode mudar: %s %s", host, state)
	}
}
