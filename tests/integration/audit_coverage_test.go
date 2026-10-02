package integration

import (
	"testing"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/users"
)

func countActions(t *testing.T, list []audit.Event) map[string]int {
	t.Helper()
	m := map[string]int{}
	for _, ev := range list {
		m[ev.Action]++
	}
	return m
}

// FR-029: as ações administrativas e de acesso deixam rastro na auditoria.
func TestAuditCoversWorkspaceActions(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Takeover(e.ctx, e.admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ReleaseLock(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	list, _ := audit.Query(e.ctx, e.d, e.org, audit.Filter{Limit: 100})
	got := countActions(t, list)
	for _, want := range []string{"workspace.start", "lock.takeover", "lock.release", "workspace.stop"} {
		if got[want] == 0 {
			t.Errorf("ação %s sem auditoria: %v", want, got)
		}
	}
	for _, ev := range list {
		if ev.Action == "workspace.stop" && (ev.ActorID != e.admin.ID || ev.Details["reason"] != "manual") {
			t.Errorf("stop sem autor ou motivo: %+v", ev)
		}
		if ev.Action == "lock.takeover" && ev.ActorID != e.admin.ID {
			t.Errorf("takeover sem autor: %+v", ev)
		}
	}
}

func TestAuditCoversAppAreaAndRecipeChanges(t *testing.T) {
	e := newOrganizeEnv(t)
	rec := audit.New(e.engine.DB)
	e.mover.Audit, e.deleter.Audit, e.areaSvc.Audit = rec, rec, rec
	us := users.New(e.engine.DB)
	admin, _ := us.Create(e.ctx, e.org, "root@acme.com", "Root", users.RoleAdmin)

	if err := e.mover.Move(e.ctx, e.org, admin.ID, e.app.App.ID, e.rh.ID, ""); err != nil {
		t.Fatal(err)
	}
	upd := &apps.RecipeUpdater{Apps: e.appsR, Recipes: e.engine.Recipes, Audit: rec}
	if _, err := upd.Apply(e.ctx, e.org, admin.ID, e.app.App.ID, e.recipe.ID); err != nil {
		t.Fatal(err)
	}
	a, err := e.areaSvc.Create(e.ctx, e.org, admin.ID, "Nova")
	if err != nil {
		t.Fatal(err)
	}
	maria, _ := us.Create(e.ctx, e.org, "m@acme.com", "M", users.RoleUser)
	if err := e.areaSvc.AddMember(e.ctx, e.org, admin.ID, a.ID, maria.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.areaSvc.RemoveMember(e.ctx, e.org, admin.ID, a.ID, maria.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.areaSvc.Rename(e.ctx, e.org, admin.ID, a.ID, "Nova área"); err != nil {
		t.Fatal(err)
	}
	if err := e.areaSvc.Delete(e.ctx, e.org, admin.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.deleter.Delete(e.ctx, e.org, admin.ID, e.app.App.ID, apps.DeleteOptions{Confirm: true}); err != nil {
		t.Fatal(err)
	}

	list, _ := audit.Query(e.ctx, e.engine.DB, e.org, audit.Filter{Limit: 200})
	got := countActions(t, list)
	for _, want := range []string{"app.create", "app.move", "app.recipe", "area.create", "area.member_add", "area.member_remove", "area.rename", "area.delete", "app.delete"} {
		if got[want] == 0 {
			t.Errorf("ação %s sem auditoria: %v", want, got)
		}
	}
}
