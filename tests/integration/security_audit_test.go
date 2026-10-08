package integration

import (
	"testing"

	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/scan"
)

func TestAuditEventsCarryTheCurrentOrLoggedTargetName(t *testing.T) {
	e := newWSEnv(t)
	rec := audit.New(e.d)
	for _, en := range []audit.Entry{
		{OrgID: e.org, ActorID: e.admin.ID, Action: "app.create", TargetType: "app", TargetID: e.app.ID},
		{OrgID: e.org, ActorID: e.admin.ID, Action: "area.update", TargetType: "area", TargetID: e.area.ID},
		{OrgID: e.org, ActorID: e.admin.ID, Action: "app.create", TargetType: "app", TargetID: "app-excluido", Details: map[string]any{"name": "antigo"}},
		{OrgID: e.org, ActorID: e.admin.ID, Action: "app.move", TargetType: "app", TargetID: "app-excluido"},
		{OrgID: e.org, ActorID: e.admin.ID, Action: "settings.update", TargetType: "settings"},
	} {
		if err := rec.Record(e.ctx, en); err != nil {
			t.Fatal(err)
		}
	}
	list, err := audit.Query(e.ctx, e.d, e.org, audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ev := range list {
		got[ev.Action+"/"+ev.TargetID] = ev.TargetName
	}
	if got["app.create/"+e.app.ID] != "orcamento" || got["area.update/"+e.area.ID] != "Financeiro" {
		t.Fatalf("nome atual do alvo: %v", got)
	}
	if got["app.create/app-excluido"] != "antigo" || got["app.move/app-excluido"] != "antigo" {
		t.Fatalf("alvo excluído deve usar o nome registrado: %v", got)
	}
	if got["settings.update/"] != "" {
		t.Fatalf("sem alvo, sem nome: %v", got)
	}
}

func TestScanAllQueuesEveryAppWithARepositoryAndShowsItAsScanning(t *testing.T) {
	e := newWSEnv(t)
	svc := &scan.Service{DB: e.d, Apps: e.apps, Areas: areas.NewRepo(e.d)}
	rows, err := svc.Summaries(e.ctx, e.org)
	if err != nil || len(rows) != 1 || rows[0].Scanning || rows[0].Status != scan.StatusNever {
		t.Fatalf("antes: %+v %v", rows, err)
	}
	n, err := svc.EnqueueAll(e.ctx, e.org, scan.TriggerPush)
	if err != nil || n != 1 {
		t.Fatalf("EnqueueAll = %d %v", n, err)
	}
	if rows, _ = svc.Summaries(e.ctx, e.org); !rows[0].Scanning {
		t.Fatalf("o app deveria aparecer como em análise: %+v", rows)
	}
	// pedir de novo não repete o que já espera
	if _, err := svc.EnqueueAll(e.ctx, e.org, scan.TriggerPush); err != nil {
		t.Fatal(err)
	}
}
