package pubbackup

import (
	"context"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db/dbtest"
)

func newRepo(t *testing.T) (*Repo, dbtest.SeededApp) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	seed := dbtest.SeedApp(t, d, org, "meu-app")
	return &Repo{DB: d}, seed
}

func publish(t *testing.T, r *Repo, appID, uuid string) {
	t.Helper()
	if _, err := r.DB.Write.Exec(`UPDATE apps SET publisher_ref = ? WHERE id = ?`, `{"appUuid":"`+uuid+`","appName":"x"}`, appID); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsDefaultToEnabledAndPersist(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	s, err := r.Settings(ctx, seed.App)
	if err != nil || !s.Enabled || s.LimitBytes != nil {
		t.Fatalf("padrão = %+v %v", s, err)
	}
	if err := r.SetEnabled(ctx, seed.App, false); err != nil {
		t.Fatal(err)
	}
	lim := int64(10 << 30)
	if err := r.SetLimit(ctx, seed.App, &lim); err != nil {
		t.Fatal(err)
	}
	s, _ = r.Settings(ctx, seed.App)
	if s.Enabled || s.LimitBytes == nil || *s.LimitBytes != lim {
		t.Fatalf("depois = %+v", s)
	}
	// religar não apaga a exceção do limite, e remover a exceção não religa o backup
	_ = r.SetEnabled(ctx, seed.App, true)
	if s, _ = r.Settings(ctx, seed.App); !s.Enabled || s.LimitBytes == nil {
		t.Fatalf("religar: %+v", s)
	}
	_ = r.SetLimit(ctx, seed.App, nil)
	if s, _ = r.Settings(ctx, seed.App); s.LimitBytes != nil || !s.Enabled {
		t.Fatalf("remover exceção: %+v", s)
	}
	// limite só com enabled padrão numa linha nova
	r2, seed2 := newRepo(t)
	_ = r2.SetLimit(ctx, seed2.App, &lim)
	if s, _ = r2.Settings(ctx, seed2.App); !s.Enabled {
		t.Fatalf("a linha criada pelo limite começa ligada: %+v", s)
	}
}

func TestStateRoundTripAndUpdate(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	st, err := r.State(ctx, seed.App)
	if err != nil || st.Coverage != CoverageNone || st.Monitoring != "unavailable" || st.AppState != "unknown" || st.VolumesBytes != nil {
		t.Fatalf("inicial = %+v %v", st, err)
	}
	size := int64(1234)
	if err := r.SaveState(ctx, State{AppID: seed.App, Coverage: CoverageFull, VolumesBytes: &size, MeasuredAt: "2026-11-04T00:00:00Z", LastOKAt: "2026-11-04T01:00:00Z", AppState: "running", Monitoring: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateState(ctx, seed.App, func(s *State) { s.Coverage, s.CoverageReason = CoverageOnlyEnv, ReasonOverLimit; s.BusyOp = OpBackup }); err != nil {
		t.Fatal(err)
	}
	st, _ = r.State(ctx, seed.App)
	if st.Coverage != CoverageOnlyEnv || st.CoverageReason != ReasonOverLimit || st.BusyOp != OpBackup || st.VolumesBytes == nil || *st.VolumesBytes != 1234 || st.LastOKAt != "2026-11-04T01:00:00Z" {
		t.Fatalf("depois = %+v", st)
	}
	if all, err := r.States(ctx); err != nil || len(all) != 1 || all[seed.App].Coverage != CoverageOnlyEnv {
		t.Fatalf("States = %+v %v", all, err)
	}
	// valores fora do conjunto do data-model são recusados pelo banco
	if err := r.SaveState(ctx, State{AppID: seed.App, Coverage: "inventado"}); err == nil {
		t.Fatal("cobertura inválida deveria ser recusada")
	}
}

func TestResetBusyMarksInterruptedOperationsAsFailed(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	_ = r.SaveState(ctx, State{AppID: seed.App, Coverage: CoverageFull, BusyOp: OpBackup})
	run, _ := r.StartRun(ctx, seed.App, KindAuto, "Padrão")
	n, err := r.ResetBusy(ctx)
	if err != nil || n != 1 {
		t.Fatalf("ResetBusy = %d %v", n, err)
	}
	st, _ := r.State(ctx, seed.App)
	if st.BusyOp != "" || st.LastError != "interrompido" || st.LastErrorAt == "" {
		t.Fatalf("estado = %+v", st)
	}
	runs, _ := r.Runs(ctx, seed.App, 10)
	if len(runs) != 1 || runs[0].ID != run || runs[0].Status != RunFailed || runs[0].Error != "interrompido" || runs[0].FinishedAt == "" {
		t.Fatalf("histórico = %+v", runs)
	}
	if n, _ := r.ResetBusy(ctx); n != 0 {
		t.Fatalf("segunda vez corrigiu %d", n)
	}
}

func TestRunsHistoryOrderAndPruning(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	a, _ := r.StartRun(ctx, seed.App, KindAuto, "A")
	b, _ := r.StartRun(ctx, seed.App, KindManual, "A, B")
	if err := r.FinishRun(ctx, a, 100, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishRun(ctx, b, 0, "destino fora do ar"); err != nil {
		t.Fatal(err)
	}
	runs, err := r.Runs(ctx, seed.App, 10)
	if err != nil || len(runs) != 2 || runs[0].ID != b || runs[0].Status != RunFailed || runs[0].Error != "destino fora do ar" || runs[1].Status != RunOK || runs[1].Bytes != 100 {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	// o histórico sobrevive à exclusão do app até a poda (sem cascata)
	if _, err := r.DB.Write.Exec(`UPDATE published_backup_runs SET started_at = ? WHERE id = ?`, time.Now().Add(-100*24*time.Hour).UTC().Format(time.RFC3339Nano), a); err != nil {
		t.Fatal(err)
	}
	if err := r.PruneRuns(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if runs, _ = r.Runs(ctx, seed.App, 10); len(runs) != 1 || runs[0].ID != b {
		t.Fatalf("depois da poda = %+v", runs)
	}
	if runs, _ = r.Runs(ctx, "outro", 0); len(runs) != 0 {
		t.Fatalf("outro app = %+v", runs)
	}
}

func TestListManagedOnlyReturnsAppsWithAPublication(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	if l, err := r.ListManaged(ctx, seed.Org); err != nil || len(l) != 0 {
		t.Fatalf("sem publicação = %+v %v", l, err)
	}
	publish(t, r, seed.App, "uuid-1")
	l, err := r.ListManaged(ctx, seed.Org)
	if err != nil || len(l) != 1 || l[0].ID != seed.App || l[0].Name != "meu-app" {
		t.Fatalf("com publicação = %+v %v", l, err)
	}
	if l, _ := r.ListManaged(ctx, "outra-org"); len(l) != 0 {
		t.Fatalf("outra org = %+v", l)
	}
}
