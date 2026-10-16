package integration

import (
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
	defaultrecipe "github.com/averitor/averitor/internal/recipes/default"
)

// Receita "Não publicar": o app só ganha repositório e ambiente de desenvolvimento, sem nada no destino.
func TestProvisioningWithoutPublisherSkipsPublicationSteps(t *testing.T) {
	e := newProvEnv(t)
	rr := recipes.NewRepo(e.d)
	base, err := rr.LatestVersion(e.ctx, e.recipe.ID)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := defaultrecipe.Spec(base.RepoConnectionID, "")
	if err != nil {
		t.Fatal(err)
	}
	rec, ver, err := rr.Create(e.ctx, e.org, "Só desenvolvimento", spec)
	if err != nil {
		t.Fatal(err)
	}
	if ver.Publishes() || ver.PublisherConnectionID != "" {
		t.Fatalf("a versão não deveria ter destino: %+v", ver)
	}
	if err := rr.SetAreas(e.ctx, rec.ID, []string{e.area.ID}); err != nil {
		t.Fatal(err)
	}

	res, err := e.svc.Create(e.ctx, e.org, "", apps.CreateInput{Name: "legado", AreaID: e.area.ID, RecipeID: rec.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	run, err := e.engine.Get(e.ctx, e.org, res.RunID)
	if err != nil || run.State != provisioning.StateDone {
		t.Fatalf("run = %+v %v", run, err)
	}

	app, _ := e.appsR.Get(e.ctx, e.org, res.App.ID)
	if app.PublicURL != "" || app.PublisherRef != "{}" || app.LastPublicationStatus != "" {
		t.Fatalf("o app não pode ter publicação: url=%q ref=%s status=%q", app.PublicURL, app.PublisherRef, app.LastPublicationStatus)
	}
	if len(e.pub.apps) != 0 || e.pub.domain != "" || e.pub.deploys.Load() != 0 {
		t.Fatalf("nada pode ser criado no destino: %v %q", e.pub.apps, e.pub.domain)
	}
	if !strings.Contains(app.RepoRef, "legado") {
		t.Fatalf("o repositório deveria existir: %s", app.RepoRef)
	}
	ws, _ := e.appsR.WorkspaceByApp(e.ctx, app.ID)
	if ws.State != apps.StateStopped {
		t.Fatalf("o ambiente deve ficar em pausa: %s", ws.State)
	}
	// só o gancho de varredura do Averitor; o de deploy depende do destino
	if len(e.repo.hooks) != 1 {
		t.Fatalf("webhooks: %+v", e.repo.hooks)
	}
	if _, ok := e.repo.hooks["https://averitor.acme.com/hooks/repo/gitea/"+app.ID]; !ok {
		t.Fatalf("falta o webhook de varredura: %+v", e.repo.hooks)
	}
}
