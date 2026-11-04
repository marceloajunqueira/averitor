package metrics

import (
	"context"
	"database/sql"

	"github.com/averitor/averitor/internal/db"
)

// Sample é um ponto do histórico.
type Sample struct {
	TS          string `json:"ts"`
	Scope       string `json:"scope"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	MemBytes    int64  `json:"memBytes"`
	CPUMillis   int64  `json:"cpuMillis"`
	DiskBytes   int64  `json:"diskBytes"`
}

// MaxHistoryRows limita a resposta do histórico (7 dias em resolução de 1 minuto por escopo).
const MaxHistoryRows = 10080

// History devolve as amostras entre from e to (RFC3339; vazios = sem limite), do escopo e do ambiente pedidos.
func History(ctx context.Context, d *db.DB, orgID, scope, workspaceID, from, to string) ([]Sample, error) {
	q := `SELECT m.ts, m.scope, COALESCE(m.workspace_id, ''), m.mem_bytes, m.cpu_millis, m.disk_bytes
		FROM metrics_samples m LEFT JOIN workspaces w ON w.id = m.workspace_id
		WHERE (m.scope = 'server' OR w.org_id = ? OR (m.scope = 'published' AND m.workspace_id IN (SELECT id FROM apps WHERE org_id = ?)))`
	args := []any{orgID, orgID}
	if scope != "" {
		q += ` AND m.scope = ?`
		args = append(args, scope)
	} else {
		q += ` AND m.scope != 'published'` // sem escopo valem os de antes; os apps publicados só vêm quando pedidos
	}
	if workspaceID != "" {
		q += ` AND m.workspace_id = ?`
		args = append(args, workspaceID)
	}
	if from != "" {
		q += ` AND m.ts >= ?`
		args = append(args, from)
	}
	if to != "" {
		q += ` AND m.ts <= ?`
		args = append(args, to)
	}
	q += ` ORDER BY m.ts DESC LIMIT ?`
	args = append(args, MaxHistoryRows)
	rows, err := d.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sample{}
	for rows.Next() {
		var s Sample
		if err := rows.Scan(&s.TS, &s.Scope, &s.WorkspaceID, &s.MemBytes, &s.CPUMillis, &s.DiskBytes); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	// do mais antigo para o mais novo, como o gráfico espera
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// Latest devolve a última leitura de memória e CPU do escopo e a última medição de disco do ambiente, com a hora dela.
func Latest(ctx context.Context, d *db.DB, scope, workspaceID string) (mem, cpu, disk int64, diskAt string, err error) {
	q := `SELECT mem_bytes, cpu_millis FROM metrics_samples WHERE scope = ? AND mem_bytes > 0`
	args := []any{scope}
	if workspaceID != "" {
		q += ` AND workspace_id = ?`
		args = append(args, workspaceID)
	}
	if e := d.Read.QueryRowContext(ctx, q+` ORDER BY ts DESC LIMIT 1`, args...).Scan(&mem, &cpu); e != nil && e != sql.ErrNoRows {
		return 0, 0, 0, "", e
	}
	if workspaceID != "" {
		if e := d.Read.QueryRowContext(ctx, `SELECT disk_bytes, ts FROM metrics_samples WHERE scope='workspace' AND workspace_id = ? AND disk_bytes > 0 ORDER BY ts DESC LIMIT 1`, workspaceID).Scan(&disk, &diskAt); e != nil && e != sql.ErrNoRows {
			return 0, 0, 0, "", e
		}
	}
	return mem, cpu, disk, diskAt, nil
}

// LatestPublished devolve a última amostra de memória e CPU de um app publicado e a hora dela; ts vazio quando não há amostra.
func LatestPublished(ctx context.Context, d *db.DB, appID string) (mem, cpu int64, ts string, err error) {
	e := d.Read.QueryRowContext(ctx, `SELECT mem_bytes, cpu_millis, ts FROM metrics_samples WHERE scope = 'published' AND workspace_id = ? ORDER BY ts DESC LIMIT 1`, appID).Scan(&mem, &cpu, &ts)
	if e != nil && e != sql.ErrNoRows {
		return 0, 0, "", e
	}
	return mem, cpu, ts, nil
}
