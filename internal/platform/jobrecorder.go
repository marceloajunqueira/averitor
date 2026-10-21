package platform

import (
	"context"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// JobRecorder grava em platform.db o resultado da última execução de cada tarefa por tenant (job_runs); a central usa isso
// para mostrar quais tenants têm tarefa falhando.
type JobRecorder struct{ DB *db.DB }

// Record implementa scheduler.Recorder. O erro é guardado sem quebras de linha e limitado a 500 caracteres.
func (j JobRecorder) Record(ctx context.Context, tenantID, job string, started time.Time, took time.Duration, runErr error) {
	msg, okAt := "", started.Add(took).UTC().Format(time.RFC3339Nano)
	if runErr != nil {
		msg, okAt = runErr.Error(), ""
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	var ok any
	if okAt != "" {
		ok = okAt
	}
	_, _ = j.DB.Write.ExecContext(ctx, `
		INSERT INTO job_runs (tenant_id, job, last_started_at, last_ok_at, last_error, duration_ms) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, job) DO UPDATE SET last_started_at = excluded.last_started_at,
			last_ok_at = COALESCE(excluded.last_ok_at, job_runs.last_ok_at), last_error = excluded.last_error, duration_ms = excluded.duration_ms`,
		tenantID, job, started.UTC().Format(time.RFC3339Nano), ok, msg, took.Milliseconds())
}
