package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Event é uma linha da trilha de auditoria para a tela do admin.
type Event struct {
	ID         string `json:"id"`
	TS         string `json:"ts"`
	ActorID    string `json:"actorId,omitempty"`
	ActorEmail string `json:"actorEmail,omitempty"`
	Action     string `json:"action"`
	TargetType string `json:"targetType,omitempty"`
	TargetID   string `json:"targetId,omitempty"`
	// TargetName é o nome atual do alvo; se ele foi excluído, o último nome registrado nos detalhes dos eventos.
	TargetName string         `json:"targetName,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
	// ViaSupport marca a ação feita em sessão de suporte da plataforma; SupportName é o único nome mostrado (o e-mail do super
	// admin fica só na auditoria da central).
	ViaSupport  bool   `json:"viaSupport,omitempty"`
	SupportName string `json:"supportName,omitempty"`
}

// SupportLabel é o nome mostrado no lugar de quem atua em sessão de suporte.
const SupportLabel = "Suporte da plataforma"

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
	q := `SELECT a.id, a.ts, COALESCE(a.actor_user_id, ''), COALESCE(u.email, ''), a.action, a.target_type, a.target_id, a.details, a.via_support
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
		var via int
		if err := rows.Scan(&e.ID, &e.TS, &e.ActorID, &e.ActorEmail, &e.Action, &e.TargetType, &e.TargetID, &details, &via); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(details), &e.Details)
		if via == 1 {
			e.ViaSupport, e.SupportName, e.ActorEmail = true, SupportLabel, ""
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	resolveTargetNames(ctx, d, orgID, out)
	return out, nil
}

// targetQueries diz onde achar o nome de cada tipo de alvo (%s recebe os marcadores dos ids).
var targetQueries = map[string]string{
	"app":        `SELECT id, name FROM apps WHERE org_id = ? AND id IN (%s)`,
	"area":       `SELECT id, name FROM areas WHERE org_id = ? AND id IN (%s)`,
	"recipe":     `SELECT id, name FROM recipes WHERE org_id = ? AND id IN (%s)`,
	"ai_key":     `SELECT id, name FROM ai_keys WHERE org_id = ? AND id IN (%s)`,
	"connection": `SELECT id, name FROM connections WHERE org_id = ? AND id IN (%s)`,
	"user":       `SELECT id, COALESCE(NULLIF(name, ''), email) FROM users WHERE org_id = ? AND id IN (%s)`,
}

// resolveTargetNames preenche TargetName: o nome atual do alvo e, se ele já não existe (app excluído, por exemplo),
// o nome que algum evento da mesma consulta guardou nos detalhes. Falhas aqui só deixam o alvo sem nome.
func resolveTargetNames(ctx context.Context, d *db.DB, orgID string, events []Event) {
	ids := map[string][]string{}
	seen := map[string]bool{}
	logged := map[string]string{}
	for _, e := range events {
		if e.TargetID == "" {
			continue
		}
		key := e.TargetType + "/" + e.TargetID
		if name, ok := e.Details["name"].(string); ok && name != "" && logged[key] == "" {
			logged[key] = name
		}
		if !seen[key] {
			seen[key] = true
			ids[e.TargetType] = append(ids[e.TargetType], e.TargetID)
		}
	}
	current := map[string]string{}
	for typ, list := range ids {
		q, ok := targetQueries[typ]
		if !ok {
			continue
		}
		args := []any{orgID}
		for _, id := range list {
			args = append(args, id)
		}
		rows, err := d.Read.QueryContext(ctx, fmt.Sprintf(q, strings.TrimSuffix(strings.Repeat("?,", len(list)), ",")), args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				current[typ+"/"+id] = name
			}
		}
		rows.Close()
	}
	for i := range events {
		key := events[i].TargetType + "/" + events[i].TargetID
		if name := current[key]; name != "" {
			events[i].TargetName = name
		} else {
			events[i].TargetName = logged[key]
		}
	}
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
