package integration

import (
	"testing"

	"github.com/averitor/averitor/internal/recipes"
)

func TestOpenResultTellsTheAgentTheInterfaceAndWhetherThereIsAPreview(t *testing.T) {
	e := newWSEnv(t)
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent != recipes.AgentZoo || res.UI != recipes.KindIDE || res.Preview {
		t.Fatalf("Receita padrão do teste (Zoo Code, sem comando de início): %+v", res)
	}
	if err := e.svc.ReleaseLock(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := e.d.Write.ExecContext(e.ctx,
		`UPDATE recipe_versions SET editor_config=?, start_command=?, preview_port=? WHERE id=?`,
		`{"agent":"opencode"}`, "serve --port={{preview.port}}", 3000, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	res, err = e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent != recipes.AgentOpenCode || res.UI != recipes.KindChat || !res.Preview {
		t.Fatalf("agente de conversa com prévia: %+v", res)
	}
}

func TestOpenResultNeedsBothCommandAndPortForPreview(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET start_command=? WHERE id=?`, "serve", e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Preview {
		t.Fatal("sem porta a prévia não está definida")
	}
}
