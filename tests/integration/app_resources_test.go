package integration

import (
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/workspaces"
)

// O limite próprio do app vale no lugar do da Receita, só para ele e só na próxima vez que o ambiente liga.
func TestStartUsesTheAppMemoryLimitInsteadOfTheRecipes(t *testing.T) {
	e := newWSEnv(t)
	e.setRecipeResources(t, `{"memoryMB":1024,"cpus":0.5,"diskMB":2048}`)
	if err := e.apps.SetResources(e.ctx, e.app.ID, 6144, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	spec := e.dock.started[e.app.ID]
	if spec.MemoryB != 6144<<20 || spec.NanoCPUs != 500_000_000 {
		t.Fatalf("memória do app e CPU da Receita: %+v", spec)
	}

	// zerar devolve o app à Receita na próxima vez que liga
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if err := e.apps.SetResources(e.ctx, e.app.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	e.dock.started = map[string]docker.StartSpec{}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if spec := e.dock.started[e.app.ID]; spec.MemoryB != 1024<<20 {
		t.Fatalf("de volta à Receita: %+v", spec)
	}
}

func TestTheAppDiskLimitReplacesTheRecipesInTheStartCheck(t *testing.T) {
	e := newWSEnv(t) // Receita com diskMB = 100
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	e.usage[e.app.ID] = 150 << 20
	if err := e.disk.MeasureApp(e.ctx, e.app, e.state(t)); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	e.dock.started = map[string]docker.StartSpec{}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); !errors.Is(err, workspaces.ErrDiskLimit) {
		t.Fatalf("com o limite da Receita (100 MB) o start é recusado: %v", err)
	}
	if err := e.apps.SetResources(e.ctx, e.app.ID, 0, 1024); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("com 1024 MB só para este app o start deve passar: %v", err)
	}
	if _, ok := e.dock.started[e.app.ID]; !ok {
		t.Fatal("o contêiner deveria ter sido criado")
	}
}
