package audit

import (
	"context"
	"encoding/json"
	"time"

	"github.com/craftero/craftero/internal/db"
)

// Event é uma linha da trilha de auditoria para a tela do admin.
type Event struct {
	ID         string         `json:"id"`
	TS         string         `json:"ts"`
	ActorID    string         `json:"actorId,omitempty"`
	ActorEmail string         `json:"actorEmail,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"targetType,omitempty"`
	TargetID   string         `json:"targetId,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

// Filter restringe a consulta; campos vazios não filtram. From e To são RFC3339.
type Filter struct {
	From, To string
	Action   string // prefixo (por exemplo, "app." ou "lock.takeover")
	Actor    string // id ou e-mail da pessoa
	Target   string // id do alvo (por exemplo, o app)
	Limit    int
}

// MaxLimit é o máximo de eventos por consulta.
const MaxLimit = 500

// Query devolve os eventos da organização, do mais novo para o mais antigo.
func Query(ctx context.Context, d *db.DB, orgID string, f Filter) ([]Event, error) {
	q := `SELECT a.id, a.ts, COALESCE(a.actor_user_id, ''), COALESCE(u.email, ''), a.action, a.target_type, a.target_id, a.details
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id WHERE a.org_id = ?`
	args := []any{orgID}
	if f.From != "" {
		q += ` AND a.ts >= ?`
		args = append(args, f.From)
	}
	if f.To != "" {
		q += ` AND a.ts <= ?`
		args = append(args, f.To)
	}
	if f.Action != "" {
		q += ` AND a.action LIKE ? ESCAPE '\'`
		args = append(args, escapeLike(f.Action)+"%")
	}
	if f.Actor != "" {
		q += ` AND (a.actor_user_id = ? OR u.email = ?)`
		args = append(args, f.Actor, f.Actor)
	}
	if f.Target != "" {
		q += ` AND a.target_id = ?`
		args = append(args, f.Target)
	}
	limit := f.Limit
	if limit <= 0 || limit > MaxLimit {
		limit = 100
	}
	q += ` ORDER BY a.ts DESC, a.rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var details string
		if err := rows.Scan(&e.ID, &e.TS, &e.ActorID, &e.ActorEmail, &e.Action, &e.TargetType, &e.TargetID, &details); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(details), &e.Details)
		out = append(out, e)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	r := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' || s[i] == '_' || s[i] == '\\' {
			r = append(r, '\\')
		}
		r = append(r, s[i])
	}
	return string(r)
}

// Prune apaga os eventos mais antigos que months meses; devolve quantos apagou.
func Prune(ctx context.Context, d *db.DB, orgID string, months int, now time.Time) (int64, error) {
	if months <= 0 {
		return 0, nil
	}
	cutoff := now.UTC().AddDate(0, -months, 0).Format(time.RFC3339Nano)
	res, err := d.Write.ExecContext(ctx, `DELETE FROM audit_log WHERE org_id = ? AND ts < ?`, orgID, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
