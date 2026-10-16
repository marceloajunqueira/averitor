package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/users"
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
	if err := e.svc.ReleaseLock(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	list, _ := audit.Query(e.ctx, e.d, e.org, audit.Filter{Limit: 100})
	got := countActions(t, list)
	for _, want := range []string{"workspace.start", "lock.release", "workspace.stop"} {
		if got[want] == 0 {
			t.Errorf("ação %s sem auditoria: %v", want, got)
		}
	}
	for _, ev := range list {
		if ev.Action == "workspace.stop" && (ev.ActorID != e.admin.ID || ev.Details["reason"] != "manual") {
			t.Errorf("stop sem autor ou motivo: %+v", ev)
		}
		if ev.Action == "lock.release" && ev.ActorID != e.admin.ID {
			t.Errorf("liberação sem autor: %+v", ev)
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

// FR-029: toda ação de auditoria listada em data-model.md existe no código (o comportamento de cada uma é testado onde ela
// acontece: hooks, publicações, variáveis, acesso e configurações).
func TestEveryDocumentedAuditActionIsRecordedByTheCode(t *testing.T) {
	doc, err := os.ReadFile("../../specs/002-publishing-management/data-model.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(doc)
	if i := strings.Index(section, "| Ação | Alvo |"); i >= 0 {
		section = section[i:]
	}
	if i := strings.Index(section, "## Alertas novos"); i >= 0 {
		section = section[:i]
	}
	var actions []string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cell := strings.SplitN(line, "|", 3)[1]
		for _, m := range regexp.MustCompile("`([a-z_]+(?:\\.[a-z_]+)+)`").FindAllStringSubmatch(cell, -1) {
			actions = append(actions, m[1])
		}
	}
	if len(actions) < 10 {
		t.Fatalf("a tabela de ações não foi lida: %v", actions)
	}
	var code strings.Builder
	err = filepath.Walk("../../internal", func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			b, _ := os.ReadFile(path)
			code.Write(b)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		if !strings.Contains(code.String(), `"`+a+`"`) {
			t.Errorf("ação %s documentada, mas nenhum código a grava", a)
		}
	}
}
