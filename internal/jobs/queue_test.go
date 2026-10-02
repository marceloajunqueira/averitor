package jobs

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func started(t *testing.T, q *Queue) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	q.Start(ctx)
}

func TestOnlyTheLimitRunsAndTheRestWaitsInOrder(t *testing.T) {
	q := &Queue{Limits: map[string]int{ClassStart: 2}}
	release := make(chan struct{})
	var running, peak atomic.Int32
	var mu sync.Mutex
	var order []string
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		k := k
		q.Submit(ClassStart, k, func(context.Context) error {
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			mu.Lock()
			order = append(order, k)
			mu.Unlock()
			<-release
			running.Add(-1)
			return nil
		})
	}
	if info, _ := q.Info(ClassStart, "e"); info.State != StateQueued || info.Position != 5 {
		t.Fatalf("antes de Start todos esperam: %+v", info)
	}
	started(t, q)
	waitFor(t, func() bool { return running.Load() == 2 })
	if info, _ := q.Info(ClassStart, "c"); info.State != StateQueued || info.Position != 1 {
		t.Fatalf("c = %+v", info)
	}
	if s := q.Stats()[1]; s.Running != 2 || s.Queued != 3 || s.Limit != 2 {
		t.Fatalf("stats = %+v", s)
	}
	close(release)
	waitFor(t, func() bool { info, _ := q.Info(ClassStart, "e"); return info.State == StateDone })
	if peak.Load() > 2 {
		t.Fatalf("passou do limite: %d", peak.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	first := order[:2]
	if len(order) != 5 || !(first[0] == "a" && first[1] == "b" || first[0] == "b" && first[1] == "a") {
		t.Fatalf("os dois primeiros a entrar devem ser a e b: %v", order)
	}
}

func TestSameKeyIsNotQueuedTwiceAndClassesDoNotBlockEachOther(t *testing.T) {
	q := &Queue{DefaultLimit: 1}
	started(t, q)
	block := make(chan struct{})
	if !q.Submit(ClassStart, "app", func(context.Context) error { <-block; return nil }) {
		t.Fatal("primeiro deve entrar")
	}
	if q.Submit(ClassStart, "app", func(context.Context) error { return nil }) {
		t.Fatal("o mesmo app não entra duas vezes")
	}
	stopped := make(chan struct{})
	q.Submit(ClassStop, "app", func(context.Context) error { close(stopped); return nil })
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("desligar não pode esperar as ligações")
	}
	close(block)
}

func TestFailureIsKeptForTheStatusAndPanicsDoNotKillTheQueue(t *testing.T) {
	q := &Queue{DefaultLimit: 1}
	started(t, q)
	boom := errors.New("sem espaço")
	if err := q.Do(context.Background(), ClassStart, "a", func(context.Context) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("Do = %v", err)
	}
	if info, ok := q.Info(ClassStart, "a"); !ok || info.State != StateFailed || !errors.Is(info.Err, boom) {
		t.Fatalf("info = %+v %v", info, ok)
	}
	if err := q.Do(context.Background(), ClassStart, "p", func(context.Context) error { panic("x") }); err == nil {
		t.Fatal("pânico deve virar erro")
	}
	if err := q.Do(context.Background(), ClassStart, "ok", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("a fila deve continuar: %v", err)
	}
	if _, ok := q.Info(ClassStart, "nunca"); ok {
		t.Fatal("desconhecido")
	}
}

func TestTimeoutInterruptsAStuckJob(t *testing.T) {
	q := &Queue{DefaultLimit: 1, Timeout: 30 * time.Millisecond}
	started(t, q)
	err := q.Do(context.Background(), ClassProvision, "x", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condição não atendida")
}

func TestActivityOfShowsBuildStartAndStopWithTheQueuePosition(t *testing.T) {
	q := &Queue{Limits: map[string]int{ClassProvision: 1}}
	release := make(chan struct{})
	block := func(context.Context) error { <-release; return nil }
	q.Submit(ClassProvision, "a", block)
	q.Submit(ClassProvision, "b", block)
	started(t, q)
	waitFor(t, func() bool { a := q.ActivityOf("a"); return a != nil && !a.Queued })
	if a := q.ActivityOf("b"); a == nil || a.Kind != ClassProvision || !a.Queued || a.Position != 1 {
		t.Fatalf("b = %+v", a)
	}
	if q.ActivityOf("outro") != nil {
		t.Fatal("app sem trabalho não tem atividade")
	}
	close(release)
	waitFor(t, func() bool { return q.ActivityOf("b") == nil })
}
