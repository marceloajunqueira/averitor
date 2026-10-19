package integration

import (
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/settings"
)

func (e *wsEnv) setRecipeResources(t *testing.T, raw string) {
	t.Helper()
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET resources=? WHERE id=?`, raw, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
}

func TestStartUsesTheDefaultResourcesFromSettingsWhenTheRecipeLeavesThemBlank(t *testing.T) {
	e := newWSEnv(t)
	e.setRecipeResources(t, `{"cpus":0.5}`)
	st := settings.Defaults()
	st.DefaultMemoryMB, st.DefaultCPUs = 3072, 2
	if _, err := e.set.Save(e.ctx, e.org, st); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	spec := e.dock.started[e.app.ID]
	if spec.MemoryB != 3072<<20 || spec.NanoCPUs != 500_000_000 {
		t.Fatalf("memória do padrão e CPU da Receita: %+v", spec)
	}
}

func TestStartWithoutAnyConfigurationUsesTheBuiltInDefaults(t *testing.T) {
	e := newWSEnv(t)
	e.setRecipeResources(t, `{}`)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if spec := e.dock.started[e.app.ID]; spec.MemoryB != 2048<<20 || spec.NanoCPUs != 1_000_000_000 {
		t.Fatalf("padrão da instalação: %+v", spec)
	}
}

func TestOpenRestartsAWorkspaceWhoseContainerDied(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if ws := e.state(t); ws.State != apps.StateRunning {
		t.Fatalf("estado = %+v", ws)
	}
	// o contêiner morreu (por exemplo, SIGKILL por falta de memória) e o banco ainda diz que está ligado
	e.dock.mu.Lock()
	delete(e.dock.running, e.app.ID)
	delete(e.dock.started, e.app.ID)
	e.dock.mu.Unlock()

	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil || !res.Started {
		t.Fatalf("a abertura deveria religar o ambiente: %+v %v", res, err)
	}
	if _, ok := e.dock.started[e.app.ID]; !ok {
		t.Fatal("o contêiner deveria ter sido criado de novo")
	}
	if ws := e.state(t); ws.State != apps.StateRunning {
		t.Fatalf("estado depois de religar = %+v", ws)
	}
}
