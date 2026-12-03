package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/settings"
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

func TestRetentionJobPurgesPublicationsAndPushesWithOrgSettings(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	if _, err := set.Save(context.Background(), org, settings.Settings{PublicationLogRetentionDays: 10, PublicationsPerApp: 25, AuditRetentionMonths: 6}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	var gotKeep int
	var gotOlder time.Time
	var gotBefore string
	j := &RetentionJob{DB: d, Settings: set, Now: func() time.Time { return now },
		PurgePublications: func(_ context.Context, o string, keep int, older time.Time) error {
			if o != org {
				t.Fatalf("org = %s", o)
			}
			gotKeep, gotOlder = keep, older
			return nil
		},
		PurgePushes: func(_ context.Context, _ string, before string) error { gotBefore = before; return nil }}
	if err := j.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotKeep != 25 || !gotOlder.Equal(now.AddDate(0, 0, -10)) || gotBefore != now.AddDate(0, -6, 0).Format(time.RFC3339Nano) {
		t.Fatalf("keep=%d older=%v before=%s", gotKeep, gotOlder, gotBefore)
	}
}

func TestGatewayJobDoesNotAlertWhenTheGatewayIsNotInUse(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	al := alerts.New(d)
	external := false
	job := &GatewayJob{DB: d, Alerts: al,
		ProtectedApps: func(context.Context, string) (int, error) { return 3, nil },
		LoginProblem:  func(context.Context, string) string { return "login_not_configured" },
		External:      func(context.Context, string) bool { return external }}
	if err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if list, _ := al.List(context.Background(), org, true, 10); len(list) != 1 {
		t.Fatalf("com o gateway em uso e o login quebrado deve alertar: %+v", list)
	}
	d2 := dbtest.Open(t)
	org2 := dbtest.SeedOrg(t, d2)
	al2 := alerts.New(d2)
	external = true
	job.DB, job.Alerts = d2, al2
	if err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if list, _ := al2.List(context.Background(), org2, true, 10); len(list) != 0 {
		t.Fatalf("sem gateway em uso não alerta: %+v", list)
	}
}

func TestAlignedJobFiresOnPeriodBoundary(t *testing.T) {
	e := &entry{job: Job{Every: time.Hour, Aligned: true}}
	e.last = time.Date(2026, 12, 3, 2, 17, 0, 0, time.UTC)
	if e.dueAt(time.Date(2026, 12, 3, 2, 59, 0, 0, time.UTC)) {
		t.Fatal("não deveria disparar antes da virada da hora")
	}
	if !e.dueAt(time.Date(2026, 12, 3, 3, 0, 5, 0, time.UTC)) {
		t.Fatal("deveria disparar na virada da hora")
	}
}
