package audit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/users"
)

func TestQueryFiltersAndPrune(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	us := users.New(d)
	ana, _ := us.Create(ctx, org, "ana@acme.com", "Ana", users.RoleAdmin)
	rec := New(d)
	for _, e := range []Entry{
		{OrgID: org, ActorID: ana.ID, Action: "app.create", TargetType: "app", TargetID: "a1", Details: map[string]any{"name": "orcamento", "apiToken": "segredo"}},
		{OrgID: org, ActorID: ana.ID, Action: "app.delete", TargetType: "app", TargetID: "a1"},
		{OrgID: org, Action: "workspace.stop", TargetType: "app", TargetID: "a1", Details: map[string]any{"reason": "ttl"}},
		{OrgID: org, ActorID: ana.ID, Action: "lock.takeover", TargetType: "app", TargetID: "a2"},
	} {
		if err := rec.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	all, err := Query(ctx, d, org, Filter{})
	if err != nil || len(all) != 4 || all[0].Action != "lock.takeover" {
		t.Fatalf("todos = %+v %v", all, err)
	}
	if got, _ := Query(ctx, d, org, Filter{Action: "app."}); len(got) != 2 {
		t.Fatalf("prefixo app. = %d", len(got))
	}
	if got, _ := Query(ctx, d, org, Filter{Action: "app_"}); len(got) != 0 {
		t.Fatal("o filtro por ação não pode tratar _ como curinga")
	}
	if got, _ := Query(ctx, d, org, Filter{Actor: "ana@acme.com"}); len(got) != 3 || got[0].ActorEmail != "ana@acme.com" {
		t.Fatalf("por e-mail = %+v", got)
	}
	if got, _ := Query(ctx, d, org, Filter{Actor: ana.ID, Limit: 2}); len(got) != 2 {
		t.Fatalf("limite = %d", len(got))
	}
	// o segredo do detalhe nunca aparece
	for _, e := range all {
		for k, v := range e.Details {
			if strings.Contains(strings.ToLower(k), "token") && v != "***" {
				t.Fatalf("segredo na auditoria: %v=%v", k, v)
			}
		}
	}
	if got, _ := Query(ctx, d, org, Filter{From: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}); len(got) != 0 {
		t.Fatal("from no futuro não devolve nada")
	}
	if got, _ := Query(ctx, d, "outra-org", Filter{}); len(got) != 0 {
		t.Fatal("outra organização não vê estes eventos")
	}

	// retenção: eventos com mais de 12 meses saem, os recentes ficam
	_, _ = d.Write.Exec(`UPDATE audit_log SET ts = ? WHERE action = 'app.delete'`, time.Now().AddDate(-2, 0, 0).UTC().Format(time.RFC3339Nano))
	n, err := Prune(ctx, d, org, 12, time.Now())
	if err != nil || n != 1 {
		t.Fatalf("prune = %d %v", n, err)
	}
	if got, _ := Query(ctx, d, org, Filter{}); len(got) != 3 {
		t.Fatalf("depois da retenção = %d", len(got))
	}
	if n, _ := Prune(ctx, d, org, 0, time.Now()); n != 0 {
		t.Fatal("retenção zero não apaga nada")
	}
}
