package platform

import (
	"context"
	"encoding/json"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Alert é um alerta da central (platform_alerts), visto pelos super admins: host indisponível, sem capacidade etc.
type Alert struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	TenantID   string         `json:"tenantId,omitempty"`
	Severity   string         `json:"severity"`
	MessageKey string         `json:"messageKey"`
	Params     map[string]any `json:"params"`
	CreatedAt  string         `json:"createdAt"`
	ReadAt     string         `json:"readAt,omitempty"`
}

// dedupWindow é o intervalo em que um alerta igual, ainda não lido, não é repetido.
const dedupWindow = 24 * time.Hour

// Alerts grava e lê os alertas da central.
type Alerts struct {
	DB  *db.DB
	Now func() time.Time
}

func (a *Alerts) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Create grava o alerta, salvo se já existe um igual (mesmo tipo e mesmos parâmetros) não lido nas últimas 24 horas.
// Devolve se gravou.
func (a *Alerts) Create(ctx context.Context, al Alert) (bool, error) {
	if al.Severity == "" {
		al.Severity = "medium"
	}
	params, err := json.Marshal(nonNil(al.Params))
	if err != nil {
		return false, err
	}
	since := a.now().UTC().Add(-dedupWindow).Format(time.RFC3339)
	var n int
	if err := a.DB.Read.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM platform_alerts WHERE kind = ? AND COALESCE(tenant_id, '') = ? AND params = ? AND read_at IS NULL AND created_at >= ?`,
		al.Kind, al.TenantID, string(params), since).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	_, err = a.DB.Write.ExecContext(ctx,
		`INSERT INTO platform_alerts (id, kind, tenant_id, severity, message_key, params, created_at) VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?)`,
		db.NewID(), al.Kind, al.TenantID, al.Severity, al.MessageKey, string(params), a.now().UTC().Format(time.RFC3339))
	return err == nil, err
}

// List devolve os alertas, do mais novo ao mais velho; unreadOnly só traz os não lidos. Limit padrão 50.
func (a *Alerts) List(ctx context.Context, unreadOnly bool, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT id, kind, COALESCE(tenant_id, ''), severity, message_key, params, created_at, COALESCE(read_at, '') FROM platform_alerts`
	if unreadOnly {
		q += ` WHERE read_at IS NULL`
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := a.DB.Read.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var al Alert
		var params string
		if err := rows.Scan(&al.ID, &al.Kind, &al.TenantID, &al.Severity, &al.MessageKey, &params, &al.CreatedAt, &al.ReadAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(params), &al.Params)
		out = append(out, al)
	}
	return out, rows.Err()
}

// MarkRead marca o alerta como lido (sem erro se já estava).
func (a *Alerts) MarkRead(ctx context.Context, id string) error {
	_, err := a.DB.Write.ExecContext(ctx, `UPDATE platform_alerts SET read_at = ? WHERE id = ? AND read_at IS NULL`, a.now().UTC().Format(time.RFC3339), id)
	return err
}

func nonNil(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
