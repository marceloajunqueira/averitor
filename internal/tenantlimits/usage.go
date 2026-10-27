package tenantlimits

import (
	"context"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db"
)

// UsageJob grava em platform.db o instantâneo de consumo do tenant do contexto (tenant_usage). É registrado com o agendador por tenant,
// que já o executa uma vez por tenant: o Run trata só o tenant do ctx.
type UsageJob struct {
	Plat *db.DB
	// TenantOf devolve o tenant do contexto (vazio = nenhum, nada a fazer).
	TenantOf func(ctx context.Context) string
	// Workspaces lista os ambientes do tenant; Latest devolve a última leitura de memória e CPU e a última medição de disco de um ambiente;
	// CountApps conta os apps do tenant.
	Workspaces func(ctx context.Context, tenantID string) ([]apps.Workspace, error)
	Latest     func(ctx context.Context, workspaceID string) (mem, cpu, disk int64, diskAt string, err error)
	CountApps  func(ctx context.Context, tenantID string) (int, error)
	Now        func() time.Time
}

// Run mede o tenant do contexto: memória e CPU reais só dos ambientes ligados, disco de todos os apps (ligado ou não).
func (j *UsageJob) Run(ctx context.Context) error {
	id := j.TenantOf(ctx)
	if id == "" {
		return nil
	}
	list, err := j.Workspaces(ctx, id)
	if err != nil {
		return err
	}
	var mem, cpu, disk, running int64
	for _, ws := range list {
		m, c, d, _, err := j.Latest(ctx, ws.ID)
		if err != nil {
			return err
		}
		disk += d
		if ws.State == apps.StateRunning {
			mem += m
			cpu += c
		}
		if ws.State == apps.StateRunning || ws.State == apps.StateStarting {
			running++
		}
	}
	created, err := j.CountApps(ctx, id)
	if err != nil {
		return err
	}
	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}
	_, err = j.Plat.Write.ExecContext(ctx,
		`INSERT INTO tenant_usage (tenant_id, mem_bytes, cpu_millis, disk_bytes, running, created, measured_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(tenant_id) DO UPDATE SET mem_bytes = excluded.mem_bytes, cpu_millis = excluded.cpu_millis, disk_bytes = excluded.disk_bytes,
		   running = excluded.running, created = excluded.created, measured_at = excluded.measured_at`,
		id, mem, cpu, disk, running, created, now.UTC().Format(time.RFC3339Nano))
	return err
}
