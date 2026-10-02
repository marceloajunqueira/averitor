package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/craftero/craftero/internal/db/dbtest"
)

func TestRecordStoresEventAndRedactsSecrets(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := New(d)
	err := r.Record(context.Background(), Entry{
		OrgID: org, Action: "recipe.update", TargetType: "recipe", TargetID: "r1",
		Details: map[string]any{
			"name":    "Padrão",
			"api_key": "sk-123",
			"nested":  map[string]any{"Authorization": "Bearer x", "ok": 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var action, details string
	var actor *string
	if err := d.Read.QueryRow(`SELECT action, actor_user_id, details FROM audit_log`).Scan(&action, &actor, &details); err != nil {
		t.Fatal(err)
	}
	if action != "recipe.update" || actor != nil {
		t.Fatalf("action=%q actor=%v", action, actor)
	}
	if strings.Contains(details, "sk-123") || strings.Contains(details, "Bearer x") {
		t.Fatalf("segredos vazaram na auditoria: %s", details)
	}
	if !strings.Contains(details, "Padrão") || !strings.Contains(details, `"ok":1`) {
		t.Fatalf("campos normais devem ser mantidos: %s", details)
	}
}
