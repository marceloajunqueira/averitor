package platform

import (
	"context"
	"encoding/json"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Audit grava e lê a auditoria da central (platform_audit): toda ação de super admin, com quem, quando, o quê e o motivo.
type Audit struct {
	DB  *db.DB
	Now func() time.Time
}

// AuditEvent é uma ação a registrar.
type AuditEvent struct {
	Actor      string // e-mail do super admin
	Action     string
	TenantID   string
	TargetType string
	TargetID   string
	Reason     string
	Details    map[string]any
}

// AuditRow é uma linha lida da auditoria.
type AuditRow struct {
	ID         string         `json:"id"`
	At         string         `json:"at"`
	Actor      string         `json:"actor"`
	Action     string         `json:"action"`
	TenantID   string         `json:"tenantId,omitempty"`
	TargetType string         `json:"targetType,omitempty"`
	TargetID   string         `json:"targetId,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

// AuditQuery filtra a leitura; campos vazios não filtram. Limit padrão 100.
type AuditQuery struct {
	TenantID string
	Actor    string
	Action   string
	From, To string // RFC 3339
	Limit    int
	Offset   int
}

func (a *Audit) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Record grava o evento. Falhar em auditar é erro: quem chama decide se a ação segue.
func (a *Audit) Record(ctx context.Context, ev AuditEvent) error {
	details := "{}"
	if len(ev.Details) > 0 {
		if b, err := json.Marshal(ev.Details); err == nil {
			details = string(b)
		}
	}
	var tenant any
	if ev.TenantID != "" {
		tenant = ev.TenantID
	}
	_, err := a.DB.Write.ExecContext(ctx,
		`INSERT INTO platform_audit (id, ts, actor_email, action, tenant_id, target_type, target_id, reason, details) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		db.NewID(), a.now().UTC().Format(time.RFC3339Nano), ev.Actor, ev.Action, tenant, ev.TargetType, ev.TargetID, ev.Reason, details)
	return err
}

// List devolve os eventos, os mais recentes primeiro.
func (a *Audit) List(ctx context.Context, q AuditQuery) ([]AuditRow, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	where, args := "1=1", []any{}
	add := func(cond string, v string) {
		if v != "" {
			where += " AND " + cond
			args = append(args, v)
		}
	}
	add("tenant_id = ?", q.TenantID)
	add("actor_email = ?", q.Actor)
	add("action = ?", q.Action)
	add("ts >= ?", q.From)
	add("ts <= ?", q.To)
	args = append(args, q.Limit, q.Offset)
	rows, err := a.DB.Read.QueryContext(ctx,
		`SELECT id, ts, actor_email, action, COALESCE(tenant_id, ''), target_type, target_id, reason, details FROM platform_audit WHERE `+where+
			` ORDER BY ts DESC, rowid DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var r AuditRow
		var details string
		if err := rows.Scan(&r.ID, &r.At, &r.Actor, &r.Action, &r.TenantID, &r.TargetType, &r.TargetID, &r.Reason, &details); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(details), &r.Details)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Purge apaga eventos mais antigos que before (retenção de 12 meses); devolve quantos.
func (a *Audit) Purge(ctx context.Context, before time.Time) (int64, error) {
	res, err := a.DB.Write.ExecContext(ctx, `DELETE FROM platform_audit WHERE ts < ?`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
