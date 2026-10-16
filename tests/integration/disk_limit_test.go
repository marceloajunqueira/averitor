package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/scheduler"
)

func TestDiskLimitJobRaisesAlertAndBlocksStart(t *testing.T) {
	e := newRecipeEnv(t)
	ctx := context.Background()
	area, _ := e.areas.Create(ctx, e.org, "Financeiro")
	spec := e.spec("")
	spec.Resources = `{"diskMB":100}`
	r, v, err := e.svc.Create(ctx, e.org, "", "Web", spec, []string{area.ID})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string) (*apps.App, *apps.Workspace) {
		app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: r.ID, RecipeVersionID: v.ID, Name: name}
		if err := e.apps.Create(ctx, app); err != nil {
			t.Fatal(err)
		}
		ws := &apps.Workspace{OrgID: e.org, AppID: app.ID, DataPath: "/data/workspaces/" + app.ID, State: apps.StateRunning}
		if err := e.apps.CreateWorkspace(ctx, ws); err != nil {
			t.Fatal(err)
		}
		return app, ws
	}
	heavy, heavyWS := mk("pesado")
	light, _ := mk("leve")
	stopped, stoppedWS := mk("parado")
	_ = e.apps.SetWorkspaceRuntime(ctx, stoppedWS.ID, apps.StateStopped, "", "")

	measured := map[string]int{}
	usage := map[string]int64{heavy.ID: 150 << 20, light.ID: 40 << 20, stopped.ID: 999 << 20}
	al := alerts.New(e.d)
	deps := &scheduler.DiskDeps{
		DB: e.d, Apps: e.apps, Recipes: e.svc.Repo, Alerts: al,
		Measure: func(_ context.Context, id string) (int64, error) { measured[id]++; return usage[id], nil },
	}
	if err := scheduler.DiskJob(deps)(ctx); err != nil {
		t.Fatal(err)
	}
	if measured[stopped.ID] != 0 || measured[heavy.ID] != 1 || measured[light.ID] != 1 {
		t.Fatalf("só ambientes ligados são medidos: %v", measured)
	}
	list, _ := al.List(ctx, e.org, true, 10)
	if len(list) != 1 || list[0].Kind != alerts.KindDiskLimit || list[0].AppID != heavy.ID {
		t.Fatalf("alertas = %+v", list)
	}
	if err := deps.Over(ctx, heavy, heavyWS); !errors.Is(err, scheduler.ErrDiskLimit) {
		t.Fatalf("acima do limite deve recusar novo start: %v", err)
	}
	if err := deps.Over(ctx, light, &apps.Workspace{ID: "outro"}); err != nil {
		t.Fatalf("sem medição não bloqueia: %v", err)
	}

	// repetir a medição não duplica o alerta não lido
	_ = scheduler.DiskJob(deps)(ctx)
	if n, _ := al.UnreadCount(ctx, e.org); n != 1 {
		t.Fatalf("alerta duplicado: %d", n)
	}

	// o ambiente acima do limite não é derrubado: o job só mede e alerta
	if ws, _ := e.apps.WorkspaceByApp(ctx, heavy.ID); ws.State != apps.StateRunning {
		t.Fatalf("estado mudou para %s", ws.State)
	}

	// o admin sobe o limite numa nova versão e aplica ao app: o start volta a ser permitido
	spec2 := e.spec("")
	spec2.Resources = `{"diskMB":500}`
	nv, err := e.svc.NewVersion(ctx, e.org, "", r.ID, spec2)
	if err != nil {
		t.Fatal(err)
	}
	upd := &apps.RecipeUpdater{Apps: e.apps, Recipes: e.svc.Repo}
	if _, err := upd.Apply(ctx, e.org, "", heavy.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	heavy, _ = e.apps.Get(ctx, e.org, heavy.ID)
	if heavy.RecipeVersionID != nv.ID {
		t.Fatal("app não passou para a nova versão")
	}
	if err := deps.Over(ctx, heavy, heavyWS); err != nil {
		t.Fatalf("com o limite maior o start deve ser permitido: %v", err)
	}
	_ = recipes.ApprovalSafe
}
