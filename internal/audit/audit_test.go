package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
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

func TestSupportActionsAreFlaggedAndTheSuperAdminEmailNeverReachesTheAPI(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := New(d)
	ctx := context.Background()
	_ = r.Record(WithSupport(ctx, "root@plataforma.com"), Entry{OrgID: org, Action: "area.create", TargetType: "area", TargetID: "a1"})
	_ = r.Record(ctx, Entry{OrgID: org, Action: "area.create", TargetType: "area", TargetID: "a2"})

	var email string
	var via int
	if err := d.Read.QueryRow(`SELECT via_support, support_email FROM audit_log WHERE target_id = 'a1'`).Scan(&via, &email); err != nil || via != 1 || email != "root@plataforma.com" {
		t.Fatalf("gravado: via=%d email=%q %v", via, email, err)
	}
	events, err := Query(ctx, d, org, Filter{})
	if err != nil || len(events) != 2 {
		t.Fatalf("Query = %v %v", events, err)
	}
	for _, e := range events {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "root@plataforma.com") {
			t.Errorf("o e-mail do super admin vazou: %s", raw)
		}
		if (e.TargetID == "a1") != e.ViaSupport || (e.ViaSupport && e.SupportName != SupportLabel) {
			t.Errorf("marca de suporte errada: %+v", e)
		}
	}
}
