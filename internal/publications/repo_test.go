package publications

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
)

func setup(t *testing.T) (*Repo, dbtest.SeededApp, *db.DB) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	return NewRepo(d), dbtest.SeedApp(t, d, org, "orcamento"), d
}

func newPub(s dbtest.SeededApp, source string) *Publication {
	return &Publication{OrgID: s.Org, AppID: s.App, Source: source, CommitSHA: "abc", CommitMessage: "primeira linha\nsegunda"}
}

func TestOnlyOneInProgressPerAppAndReplace(t *testing.T) {
	r, s, _ := setup(t)
	ctx := context.Background()
	a := newPub(s, SourceManual)
	if err := r.Create(ctx, a, false); err != nil {
		t.Fatal(err)
	}
	if a.CommitMessage != "primeira linha\nsegunda" {
		// a mensagem é cortada só no banco
		t.Fatalf("o struct não deve ser alterado: %q", a.CommitMessage)
	}
	got, _ := r.Get(ctx, s.App, a.ID)
	if got.CommitMessage != "primeira linha" || got.State != StateQueued || got.Stage != "queued" || len(got.Stages) != 1 {
		t.Fatalf("recém criada: %+v", got)
	}
	if err := r.Create(ctx, newPub(s, SourceManual), false); !errors.Is(err, ErrInProgress) {
		t.Fatalf("segunda sem replace deve falhar: %v", err)
	}
	b := newPub(s, SourcePush)
	if err := r.Create(ctx, b, true); err != nil {
		t.Fatalf("com replace: %v", err)
	}
	old, _ := r.Get(ctx, s.App, a.ID)
	if old.State != StateCancelled {
		t.Fatalf("a anterior deve ser cancelada: %+v", old)
	}
	if cur, _ := r.InProgress(ctx, s.App); cur == nil || cur.ID != b.ID {
		t.Fatalf("em andamento: %+v", cur)
	}
}

func TestStagesFinishAndActiveSwitch(t *testing.T) {
	r, s, _ := setup(t)
	ctx := context.Background()
	a := newPub(s, SourcePush)
	_ = r.Create(ctx, a, true)
	for _, st := range []string{"fetching", "building", "building", "starting"} {
		if err := r.SetStage(ctx, a.ID, st); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := r.Get(ctx, s.App, a.ID)
	if got.State != StateRunning || got.Stage != "starting" || len(got.Stages) != 4 { // queued, fetching, building, starting
		t.Fatalf("etapas: %+v", got)
	}
	if err := r.Finish(ctx, a.ID, Result{State: StateSuccess, LogTail: "ok"}); err != nil {
		t.Fatal(err)
	}
	got, _ = r.Get(ctx, s.App, a.ID)
	if !got.Active || got.State != StateSuccess || got.Stage != "live" || got.FinishedAt == "" {
		t.Fatalf("sucesso: %+v", got)
	}
	// uma falha não muda a ativa
	b := newPub(s, SourceManual)
	_ = r.Create(ctx, b, false)
	_ = r.SetStage(ctx, b.ID, "building")
	if err := r.Finish(ctx, b.ID, Result{State: StateFailed, FailedStage: "building", LogTail: "erro", LogTruncated: true}); err != nil {
		t.Fatal(err)
	}
	failed, _ := r.Get(ctx, s.App, b.ID)
	active, _ := r.Active(ctx, s.App)
	if failed.Active || failed.State != StateFailed || failed.FailedStage != "building" || !failed.LogTruncated || active == nil || active.ID != a.ID {
		t.Fatalf("falha: %+v ativa=%+v", failed, active)
	}
	// um novo sucesso troca a ativa (no máximo uma por app)
	c := newPub(s, SourceRollback)
	_ = r.Create(ctx, c, false)
	_ = r.Finish(ctx, c.ID, Result{State: StateSuccess})
	if active, _ = r.Active(ctx, s.App); active.ID != c.ID {
		t.Fatalf("ativa deveria ser a nova: %+v", active)
	}
	if old, _ := r.Get(ctx, s.App, a.ID); old.Active {
		t.Fatal("a antiga perde active")
	}
	// terminar duas vezes não muda nada
	if err := r.Finish(ctx, c.ID, Result{State: StateFailed}); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.Get(ctx, s.App, c.ID); again.State != StateSuccess {
		t.Fatalf("finish é idempotente: %+v", again)
	}
}

func TestPurgeKeepsActiveInProgressAndLastFailure(t *testing.T) {
	r, s, d := setup(t)
	ctx := context.Background()
	mk := func(state string, ago time.Duration) string {
		p := newPub(s, SourcePush)
		p.ID = db.NewID()
		started := time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)
		if _, err := d.Write.Exec(`INSERT INTO publications (id, org_id, app_id, source, state, stage, started_at, active) VALUES (?, ?, ?, 'push', ?, 'queued', ?, ?)`,
			p.ID, s.Org, s.App, state, started, boolInt(false)); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	oldFail := mk("failed", 90*24*time.Hour)
	oldOK := mk("success", 80*24*time.Hour)
	failRecent := mk("failed", 48*time.Hour)
	_ = oldFail
	active := mk("success", 24*time.Hour)
	if _, err := d.Write.Exec(`UPDATE publications SET active = 1 WHERE id = ?`, active); err != nil {
		t.Fatal(err)
	}
	// em andamento muito antigo não pode ser apagado
	inProgress := mk("running", 100*24*time.Hour)

	n, err := r.Purge(ctx, s.Org, 50, time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	list, _ := r.List(ctx, s.App, 100)
	for _, p := range list {
		left[p.ID] = true
	}
	if n != 2 || left[oldFail] || left[oldOK] || !left[failRecent] || !left[active] || !left[inProgress] {
		t.Fatalf("apagadas=%d restantes=%v", n, left)
	}
	// o limite por app apaga as mais antigas e preserva a ativa e a última falha
	for i := 0; i < 3; i++ {
		mk("success", time.Duration(i+1)*time.Hour)
	}
	if n, _ = r.Purge(ctx, s.Org, 2, time.Now().Add(-365*24*time.Hour)); n == 0 {
		t.Fatal("o limite por app deveria apagar publicações")
	}
	if a, _ := r.Active(ctx, s.App); a == nil || a.ID != active {
		t.Fatal("a ativa nunca é apagada")
	}
}
