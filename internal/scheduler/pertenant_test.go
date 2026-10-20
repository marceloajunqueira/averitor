package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/orgctx"
)

type fakeRecorder struct {
	mu   sync.Mutex
	runs []string // "tenant|job|erro?"
}

func (f *fakeRecorder) Record(_ context.Context, tenantID, job string, _ time.Time, _ time.Duration, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := tenantID + "|" + job
	if err != nil {
		s += "|erro"
	}
	f.runs = append(f.runs, s)
}

func (f *fakeRecorder) has(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.runs {
		if r == s {
			return true
		}
	}
	return false
}

func runScheduler(t *testing.T, s *Scheduler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestPerTenantJobRunsOncePerTenantWithItsContext(t *testing.T) {
	s := New(2*time.Millisecond, nil)
	s.SetTenants(func(context.Context) []string { return []string{"a", "b", "c"} })
	rec := &fakeRecorder{}
	s.SetRecorder(rec)
	var mu sync.Mutex
	seen := map[string]int{}
	s.RegisterPerTenant("conta", time.Hour, 0, func(ctx context.Context) error {
		id, _ := orgctx.ID(ctx)
		mu.Lock()
		seen[id]++
		mu.Unlock()
		return nil
	})
	runScheduler(t, s)
	waitFor(t, func() bool { return rec.has("a|conta") && rec.has("b|conta") && rec.has("c|conta") })
	mu.Lock()
	defer mu.Unlock()
	for _, id := range []string{"a", "b", "c"} {
		if seen[id] != 1 {
			t.Errorf("tenant %s rodou %d vezes (a cadência é de 1 hora)", id, seen[id])
		}
	}
}

func TestSlowOrFailingTenantDoesNotDelayTheOthers(t *testing.T) {
	s := New(2*time.Millisecond, nil)
	s.SetTenants(func(context.Context) []string { return []string{"lento", "falha", "pânico", "ok"} })
	rec := &fakeRecorder{}
	s.SetRecorder(rec)
	release := make(chan struct{})
	var okRuns atomic.Int32
	s.RegisterPerTenant("tarefa", 5*time.Millisecond, time.Minute, func(ctx context.Context) error {
		switch id, _ := orgctx.ID(ctx); id {
		case "lento":
			<-release // trava até o fim do teste
		case "falha":
			return errors.New("falhou")
		case "pânico":
			panic("boom")
		default:
			okRuns.Add(1)
		}
		return nil
	})
	runScheduler(t, s)
	t.Cleanup(func() { close(release) })                  // roda antes de o agendador parar, senão ele espera o tenant travado para sempre
	waitFor(t, func() bool { return okRuns.Load() >= 3 }) // o tenant saudável segue rodando a cada ciclo
	waitFor(t, func() bool { return rec.has("falha|tarefa|erro") && rec.has("pânico|tarefa|erro") })
	if rec.has("lento|tarefa") {
		t.Error("o tenant travado ainda não terminou, então não há registro dele")
	}
}

func TestPerTenantJobWithoutTenantSourceRunsOnceWithoutTenant(t *testing.T) {
	s := New(2*time.Millisecond, nil)
	var n atomic.Int32
	s.RegisterPerTenant("x", time.Hour, 0, func(ctx context.Context) error {
		if id, ok := orgctx.ID(ctx); ok {
			t.Errorf("não deveria ter tenant: %q", id)
		}
		n.Add(1)
		return nil
	})
	runScheduler(t, s)
	waitFor(t, func() bool { return n.Load() == 1 })
}
