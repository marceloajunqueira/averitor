package tenantlimits

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func i64(n int64) *int64 { return &n }

func TestGuardRefusesWhenCreatedReachedTheMaxCountingLive(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, "t1", Limits{MaxCreated: i64(2)}, "ana"); err != nil {
		t.Fatal(err)
	}
	live := 1
	g := &Guard{Store: s, CountApps: func(context.Context, string) (int, error) { return live, nil }}
	rel, err := g.AdmitCreate(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	rel()
	live = 2 // o instantâneo de uso ainda diz 0: vale a contagem ao vivo
	_, err = g.AdmitCreate(ctx, "t1")
	var le *LimitError
	if !errors.As(err, &le) || le.Limit != "created" || le.Current != 2 || le.Max != 2 {
		t.Fatalf("AdmitCreate = %v", err)
	}
}

func TestGuardWithoutLimitsPassesAndMovingWins(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	g := &Guard{Store: s, CountApps: func(context.Context, string) (int, error) { return 99, nil }}
	rel, err := g.AdmitCreate(ctx, "sem-limite")
	if err != nil {
		t.Fatal(err)
	}
	rel()
	_ = s.Put(ctx, "t1", Limits{MaxCreated: i64(5)}, "ana")
	g.Moving = func(context.Context, string) bool { return true }
	var moving *MovingError
	if _, err := g.AdmitCreate(ctx, "t1"); !errors.As(err, &moving) {
		t.Fatalf("em manutenção = %v", err)
	}
	if moving.APIError().Code != "tenant.moving" {
		t.Fatalf("código = %s", moving.APIError().Code)
	}
}

func TestGuardKeepsConcurrentCreationsWithinTheLimit(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	_ = s.Put(ctx, "t1", Limits{MaxCreated: i64(3)}, "ana")
	var created atomic.Int64
	g := &Guard{Store: s, CountApps: func(context.Context, string) (int, error) { return int(created.Load()), nil }}
	var wg sync.WaitGroup
	var ok atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := g.AdmitCreate(ctx, "t1")
			if err != nil {
				return
			}
			time.Sleep(2 * time.Millisecond) // a gravação do app acontece sob o bloqueio
			created.Add(1)
			ok.Add(1)
			release()
		}()
	}
	wg.Wait()
	if ok.Load() != 3 || created.Load() != 3 {
		t.Fatalf("criados=%d aceitos=%d (esperado 3)", created.Load(), ok.Load())
	}
}
