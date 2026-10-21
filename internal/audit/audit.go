// Package audit grava a trilha de auditoria (quem fez o quê e quando), sem segredos.
package audit

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/averitor/averitor/internal/db"
)

// Entry é um evento auditável.
type Entry struct {
	OrgID      string
	ActorID    string // vazio para ações do sistema
	Action     string // ex.: app.create, lock.takeover
	TargetType string
	TargetID   string
	Details    map[string]any
}

type supportKey struct{}

// WithSupport marca o contexto como o de uma sessão de suporte da plataforma: toda ação auditada nele grava viaSupport e o
// e-mail do super admin, que a API do tenant nunca mostra (só "Suporte da plataforma").
func WithSupport(ctx context.Context, superAdminEmail string) context.Context {
	return context.WithValue(ctx, supportKey{}, superAdminEmail)
}

// SupportFrom devolve o e-mail do super admin da sessão de suporte do contexto.
func SupportFrom(ctx context.Context) (string, bool) {
	e, ok := ctx.Value(supportKey{}).(string)
	return e, ok && e != ""
}

// Recorder grava eventos no audit_log.
type Recorder struct{ db *db.DB }

func New(d *db.DB) *Recorder { return &Recorder{db: d} }

var sensitive = []string{"secret", "token", "password", "passwd", "key", "credential", "authorization"}

func redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			lk := strings.ToLower(k)
			hidden := false
			for _, s := range sensitive {
				if strings.Contains(lk, s) {
					hidden = true
					break
				}
			}
			if hidden {
				out[k] = "***"
			} else {
				out[k] = redact(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = redact(t[i])
		}
		return out
	default:
		return v
	}
}

// Record grava o evento; valores de campos com nome de segredo são substituídos por "***".
func (r *Recorder) Record(ctx context.Context, e Entry) error {
	details := "{}"
	if len(e.Details) > 0 {
		b, err := json.Marshal(redact(e.Details))
		if err != nil {
			return err
		}
		details = string(b)
	}
	var actor any
	if e.ActorID != "" {
		actor = e.ActorID
	}
	supportEmail, isSupport := SupportFrom(ctx)
	via := 0
	if isSupport {
		via = 1
	}
	_, err := r.db.Write.ExecContext(ctx,
		`INSERT INTO audit_log (id, org_id, ts, actor_user_id, action, target_type, target_id, details, via_support, support_email) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		db.NewID(), e.OrgID, db.Now(), actor, e.Action, e.TargetType, e.TargetID, details, via, supportEmail)
	return err
}
