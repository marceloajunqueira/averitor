package integration

import (
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/workspaces"
)

func TestUsageShowsDiskAndLimitsAndOnlyCountsMemoryWhileRunning(t *testing.T) {
	e := newWSEnv(t)
	insert := func(ts string, mem, disk int64) {
		t.Helper()
		if _, err := e.d.Write.ExecContext(e.ctx, `INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES (?, 'workspace', ?, ?, 10, ?)`, ts, e.ws.ID, mem, disk); err != nil {
			t.Fatal(err)
		}
	}
	insert("2026-11-01T10:00:00Z", 300<<20, 0)
	insert("2026-11-01T10:05:00Z", 0, 40<<20)

	u, err := e.svc.Usage(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.State != "stopped" || u.MemBytes != 0 || u.DiskBytes != 40<<20 || u.MemLimitBytes != 512<<20 || u.DiskLimitBytes != 100<<20 || u.DiskMeasuredAt == "" {
		t.Fatalf("parado: %+v", u)
	}

	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	u, err = e.svc.Usage(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u.State != "running" || u.MemBytes != 300<<20 {
		t.Fatalf("ligado: %+v", u)
	}
}

func TestUsageIsDeniedToWhoCannotAccessTheApp(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Usage(e.ctx, e.out, e.app.ID); !errors.Is(err, workspaces.ErrNoAccess) {
		t.Fatalf("quem não tem acesso: %v", err)
	}
}
