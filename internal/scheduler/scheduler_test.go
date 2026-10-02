package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condição não atingida a tempo")
}

func TestJobsRunPeriodically(t *testing.T) {
	s := New(5*time.Millisecond, nil)
	var n atomic.Int32
	s.Register("conta", 10*time.Millisecond, func(context.Context) error { n.Add(1); return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, func() bool { return n.Load() >= 3 })
	cancel()
	<-done
}

func TestJobDoesNotOverlap(t *testing.T) {
	s := New(2*time.Millisecond, nil)
	var running, maxRunning, runs atomic.Int32
	s.Register("lento", time.Millisecond, func(context.Context) error {
		c := running.Add(1)
		for {
			m := maxRunning.Load()
			if c <= m || maxRunning.CompareAndSwap(m, c) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		runs.Add(1)
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, func() bool { return runs.Load() >= 2 })
	cancel()
	<-done
	if maxRunning.Load() != 1 {
		t.Fatalf("o mesmo job rodou em paralelo: %d", maxRunning.Load())
	}
}

func TestFailingAndPanickingJobsKeepScheduling(t *testing.T) {
	s := New(2*time.Millisecond, nil)
	var errRuns, panicRuns atomic.Int32
	s.Register("erro", time.Millisecond, func(context.Context) error { errRuns.Add(1); return errors.New("falhou") })
	s.Register("panico", time.Millisecond, func(context.Context) error { panicRuns.Add(1); panic("boom") })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, func() bool { return errRuns.Load() >= 2 && panicRuns.Load() >= 2 })
	cancel()
	<-done
}

func TestRunStopsOnCancelAndWaitsJobs(t *testing.T) {
	s := New(time.Millisecond, nil)
	var finished atomic.Bool
	started := make(chan struct{})
	s.Register("longo", time.Hour, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		time.Sleep(10 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	<-started
	cancel()
	<-done
	if !finished.Load() {
		t.Fatal("Run deve esperar o job em andamento terminar")
	}
}
