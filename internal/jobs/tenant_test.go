package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/orgctx"
)

func TestJobRunsWithTheTenantOfTheRequest(t *testing.T) {
	q := &Queue{}
	started(t, q)
	got := make(chan string, 1)
	q.SubmitFor("tenant-a", ClassStart, "app1", func(ctx context.Context) error {
		id, _ := orgctx.ID(ctx)
		got <- id
		return nil
	})
	select {
	case id := <-got:
		if id != "tenant-a" {
			t.Fatalf("tenant do trabalho = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("o trabalho não rodou")
	}

	// SubmitCtx e Do herdam o tenant do contexto de quem pede
	ctx := orgctx.With(context.Background(), "tenant-b")
	q.SubmitCtx(ctx, ClassStart, "app2", func(ctx context.Context) error {
		id, _ := orgctx.ID(ctx)
		got <- id
		return nil
	})
	if id := <-got; id != "tenant-b" {
		t.Errorf("SubmitCtx: %q", id)
	}
	if err := q.Do(ctx, ClassStop, "app3", func(ctx context.Context) error {
		id, _ := orgctx.ID(ctx)
		got <- id
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if id := <-got; id != "tenant-b" {
		t.Errorf("Do: %q", id)
	}
}

func TestSubmitWithoutTenantStillWorksAsBefore(t *testing.T) {
	q := &Queue{}
	started(t, q)
	var ran atomic.Bool
	q.Submit(ClassStart, "x", func(ctx context.Context) error {
		if id, ok := orgctx.ID(ctx); ok {
			t.Errorf("não deveria ter tenant: %q", id)
		}
		ran.Store(true)
		return nil
	})
	waitFor(t, ran.Load)
}

func TestCancelTenantRemovesOnlyItsWaitingJobs(t *testing.T) {
	q := &Queue{Limits: map[string]int{ClassStart: 1}}
	release := make(chan struct{})
	q.SubmitFor("a", ClassStart, "a-run", func(context.Context) error { <-release; return nil })
	q.SubmitFor("a", ClassStart, "a-wait1", func(context.Context) error { return nil })
	q.SubmitFor("b", ClassStart, "b-wait", func(context.Context) error { return nil })
	q.SubmitFor("a", ClassStart, "a-wait2", func(context.Context) error { return nil })
	started(t, q)
	waitFor(t, func() bool { info, _ := q.Info(ClassStart, "a-run"); return info.State == StateRunning })

	if n := q.CancelTenant("a"); n != 2 {
		t.Fatalf("cancelados = %d; esperava 2 (os que esperam; o que executa segue)", n)
	}
	if info, _ := q.Info(ClassStart, "a-wait1"); info.State != StateFailed || !errors.Is(info.Err, ErrCanceled) {
		t.Errorf("a-wait1 = %+v", info)
	}
	if info, _ := q.Info(ClassStart, "a-run"); info.State != StateRunning {
		t.Errorf("o pedido em execução não pode ser interrompido: %+v", info)
	}
	if info, _ := q.Info(ClassStart, "b-wait"); info.State != StateQueued {
		t.Errorf("o pedido do outro tenant não pode ser cancelado: %+v", info)
	}
	close(release)
	waitFor(t, func() bool { info, _ := q.Info(ClassStart, "b-wait"); return info.State == StateDone })
	// depois de cancelado, o mesmo pedido pode ser feito de novo
	if !q.SubmitFor("a", ClassStart, "a-wait1", func(context.Context) error { return nil }) {
		t.Error("um pedido cancelado deve poder ser refeito")
	}
}

func TestCancelQueuedChecksTenantAndState(t *testing.T) {
	q := &Queue{Limits: map[string]int{ClassStart: 1}}
	release := make(chan struct{})
	defer close(release)
	q.SubmitFor("a", ClassStart, "run", func(context.Context) error { <-release; return nil })
	q.SubmitFor("a", ClassStart, "wait", func(context.Context) error { return nil })
	started(t, q)
	waitFor(t, func() bool { info, _ := q.Info(ClassStart, "run"); return info.State == StateRunning })

	if q.CancelQueued("b", ClassStart, "wait") {
		t.Error("outro tenant não pode cancelar")
	}
	if q.CancelQueued("a", ClassStart, "run") {
		t.Error("pedido em execução não é cancelado")
	}
	if q.CancelQueued("a", ClassStart, "nao-existe") {
		t.Error("pedido inexistente")
	}
	if !q.CancelQueued("", ClassStart, "wait") { // central: sem tenant, cancela qualquer um
		t.Error("a central deve poder cancelar")
	}
}

func TestSnapshotListsJobsWithTheirTenant(t *testing.T) {
	q := &Queue{Limits: map[string]int{ClassStart: 1}}
	release := make(chan struct{})
	defer close(release)
	q.SubmitFor("a", ClassStart, "run", func(context.Context) error { <-release; return nil })
	q.SubmitFor("b", ClassStart, "w1", func(context.Context) error { return nil })
	q.SubmitFor("a", ClassStart, "w2", func(context.Context) error { return nil })
	started(t, q)
	waitFor(t, func() bool { info, _ := q.Info(ClassStart, "run"); return info.State == StateRunning })

	s := q.Snapshot()
	if len(s.Classes) != 4 || len(s.Jobs) != 3 {
		t.Fatalf("snapshot = %+v", s)
	}
	want := map[string]JobInfo{
		"run": {TenantID: "a", Class: ClassStart, Key: "run", State: StateRunning},
		"w1":  {TenantID: "b", Class: ClassStart, Key: "w1", State: StateQueued, Position: 1},
		"w2":  {TenantID: "a", Class: ClassStart, Key: "w2", State: StateQueued, Position: 2},
	}
	for _, j := range s.Jobs {
		if w, ok := want[j.Key]; !ok || w != j {
			t.Errorf("job %+v; esperava %+v", j, want[j.Key])
		}
	}
}
