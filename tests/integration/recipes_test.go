package integration

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/recipes"
	defaultrecipe "github.com/averitor/averitor/internal/recipes/default"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/settings"
)

type recipeEnv struct {
	ctx    context.Context
	d      *db.DB
	org    string
	svc    *recipes.Service
	conns  *connections.Service
	areas  *areas.Repo
	apps   *apps.Repo
	set    *settings.Service
	repoID string
	pubID  string
}

func newRecipeEnv(t *testing.T) *recipeEnv {
	t.Helper()
	d := dbtest.Open(t)
	sl, _ := secrets.New(bytes.Repeat([]byte{4}, 32))
	e := &recipeEnv{ctx: context.Background(), d: d, org: dbtest.SeedOrg(t, d)}
	e.conns = connections.New(d, sl, nil)
	e.areas = areas.NewRepo(d)
	e.apps = apps.NewRepo(d)
	e.set = settings.New(d)
	e.svc = &recipes.Service{Repo: recipes.NewRepo(d), Areas: e.areas, Conns: e.conns, Audit: audit.New(d)}
	repo, err := e.conns.Create(e.ctx, e.org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "Gitea"})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := e.conns.Create(e.ctx, e.org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "Coolify"})
	if err != nil {
		t.Fatal(err)
	}
	e.repoID, e.pubID = repo.ID, pub.ID
	return e
}

func (e *recipeEnv) spec(agents string) recipes.VersionSpec {
	return recipes.VersionSpec{RepoConnectionID: e.repoID, PublisherConnectionID: e.pubID, AgentsMD: agents,
		InitialFiles: `[{"path":"compose.yaml","content":"services: {}"}]`}
}

func TestRecipeVersioningDoesNotChangeExistingApps(t *testing.T) {
	e := newRecipeEnv(t)
	area, _ := e.areas.Create(e.ctx, e.org, "Financeiro")
	r, v1, err := e.svc.Create(e.ctx, e.org, "", "Web", e.spec("v1"), []string{area.ID})
	if err != nil {
		t.Fatal(err)
	}
	if v1.ApprovalPolicy != recipes.ApprovalSafe || v1.Image != "" {
		t.Fatalf("padrões da versão: %+v", v1)
	}
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: r.ID, RecipeVersionID: v1.ID, Name: "orcamento"}
	if err := e.apps.Create(e.ctx, app); err != nil {
		t.Fatal(err)
	}

	v2, err := e.svc.NewVersion(e.ctx, e.org, "", r.ID, e.spec("v2"))
	if err != nil || v2.Version != 2 {
		t.Fatalf("nova versão: %+v %v", v2, err)
	}
	got, _ := e.apps.Get(e.ctx, e.org, app.ID)
	if got.RecipeVersionID != v1.ID {
		t.Fatal("o app existente não pode mudar de versão sozinho")
	}
	if pinned, _ := e.svc.Repo.GetVersion(e.ctx, got.RecipeVersionID); pinned.AgentsMD != "v1" {
		t.Fatalf("instruções do app mudaram: %q", pinned.AgentsMD)
	}
}

func TestRecipeAvailabilityByArea(t *testing.T) {
	e := newRecipeEnv(t)
	fin, _ := e.areas.Create(e.ctx, e.org, "Financeiro")
	rh, _ := e.areas.Create(e.ctx, e.org, "RH")
	r, _, err := e.svc.Create(e.ctx, e.org, "", "Web", e.spec(""), []string{fin.ID})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.Repo.ForArea(e.ctx, e.org, fin.ID); len(list) != 1 || list[0].ID != r.ID {
		t.Fatalf("Financeiro deve ver a receita: %+v", list)
	}
	if list, _ := e.svc.Repo.ForArea(e.ctx, e.org, rh.ID); len(list) != 0 {
		t.Fatalf("RH não deve ver a receita: %+v", list)
	}
	if err := e.svc.SetAreas(e.ctx, e.org, "", r.ID, []string{rh.ID}); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.Repo.ForArea(e.ctx, e.org, fin.ID); len(list) != 0 {
		t.Fatal("Financeiro perdeu o acesso e não deveria ver mais")
	}
	if err := e.svc.SetAreas(e.ctx, e.org, "", r.ID, []string{"inexistente"}); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("área inexistente: %v", err)
	}
}

func TestDeleteRecipeInUseIsBlocked(t *testing.T) {
	e := newRecipeEnv(t)
	area, _ := e.areas.Create(e.ctx, e.org, "Financeiro")
	r, v, _ := e.svc.Create(e.ctx, e.org, "", "Web", e.spec(""), nil)
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: r.ID, RecipeVersionID: v.ID, Name: "orcamento"}
	if err := e.apps.Create(e.ctx, app); err != nil {
		t.Fatal(err)
	}
	err := e.svc.Delete(e.ctx, e.org, "", r.ID)
	var inUse *recipes.InUseError
	if !errors.As(err, &inUse) || len(inUse.AppIDs) != 1 || inUse.AppIDs[0] != app.ID {
		t.Fatalf("err = %v", err)
	}
	if err := e.apps.Delete(e.ctx, e.org, app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(e.ctx, e.org, "", r.ID); err != nil {
		t.Fatalf("sem apps a exclusão deve funcionar: %v", err)
	}
}

func TestRenameRecipe(t *testing.T) {
	e := newRecipeEnv(t)
	area, _ := e.areas.Create(e.ctx, e.org, "Financeiro")
	r, v, _ := e.svc.Create(e.ctx, e.org, "", "Web", e.spec(""), nil)
	other, _, _ := e.svc.Create(e.ctx, e.org, "", "Outra", e.spec(""), nil)
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: r.ID, RecipeVersionID: v.ID, Name: "orcamento"}
	if err := e.apps.Create(e.ctx, app); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Rename(e.ctx, e.org, "", r.ID, "  Painel  "); err != nil {
		t.Fatalf("renomear: %v", err)
	}
	if got, _ := e.svc.Repo.Get(e.ctx, e.org, r.ID); got == nil || got.Name != "Painel" {
		t.Fatalf("nome depois de renomear = %+v", got)
	}
	if err := e.svc.Rename(e.ctx, e.org, "", r.ID, "Outra"); !errors.Is(err, recipes.ErrNameTaken) {
		t.Fatalf("nome de outra Receita: %v", err)
	}
	if err := e.svc.Rename(e.ctx, e.org, "", r.ID, "  "); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("nome vazio: %v", err)
	}
	if err := e.svc.Rename(e.ctx, e.org, "", "nao-existe", "X"); !errors.Is(err, recipes.ErrNotFound) {
		t.Fatalf("Receita inexistente: %v", err)
	}
	if got, _ := e.apps.Get(e.ctx, e.org, app.ID); got == nil || got.RecipeID != r.ID || got.RecipeVersionID != v.ID {
		t.Fatalf("o app deve continuar na mesma Receita e versão: %+v", got)
	}
	_ = other
}

func TestRecipeValidation(t *testing.T) {
	e := newRecipeEnv(t)
	bad := e.spec("")
	bad.ApprovalPolicy = "tudo"
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "A", bad, nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("política inválida: %v", err)
	}
	swapped := recipes.VersionSpec{RepoConnectionID: e.pubID, PublisherConnectionID: e.repoID}
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "B", swapped, nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("conexões de tipo trocado: %v", err)
	}
	low := e.spec("")
	low.Resources = `{"memoryMB":16}`
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "C", low, nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("recursos mínimos: %v", err)
	}
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "  ", e.spec(""), nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("nome vazio: %v", err)
	}
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "Web", e.spec(""), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "Web", e.spec(""), nil); !errors.Is(err, recipes.ErrNameTaken) {
		t.Fatalf("nome repetido: %v", err)
	}
	full := e.spec("")
	full.ApprovalPolicy = recipes.ApprovalFull
	if _, v, err := e.svc.Create(e.ctx, e.org, "", "Livre", full, nil); err != nil || v.ApprovalPolicy != recipes.ApprovalFull {
		t.Fatalf("política full: %v", err)
	}
}

func TestDefaultRecipeSeededOnceAfterConnectionsExist(t *testing.T) {
	d := dbtest.Open(t)
	sl, _ := secrets.New(bytes.Repeat([]byte{4}, 32))
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	conns := connections.New(d, sl, nil)
	svc := &recipes.Service{Repo: recipes.NewRepo(d), Areas: areas.NewRepo(d), Conns: conns}
	seeder := &defaultrecipe.Seeder{Recipes: svc, Conns: conns, Flags: settings.New(d)}

	if ok, err := seeder.EnsureDefault(ctx, org); err != nil || ok {
		t.Fatalf("sem conexões nada deve ser semeado: %v %v", ok, err)
	}
	_, _ = conns.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	if ok, _ := seeder.EnsureDefault(ctx, org); ok {
		t.Fatal("falta a conexão de publicação")
	}
	_, _ = conns.Create(ctx, org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	ok, err := seeder.EnsureDefault(ctx, org)
	if err != nil || !ok {
		t.Fatalf("deveria semear: %v %v", ok, err)
	}
	list, _ := svc.Repo.List(ctx, org)
	if len(list) != 1 || list[0].Name != defaultrecipe.Name {
		t.Fatalf("receitas = %+v", list)
	}
	v, _ := svc.Repo.LatestVersion(ctx, list[0].ID)
	if v.Image != "" {
		t.Fatalf("a Receita padrão não congela a imagem: %q", v.Image)
	}
	if v.ApprovalPolicy != recipes.ApprovalFull || v.Stack != "streamlit" || v.PromptProfile == "" || v.PromptWorkflow == "" {
		t.Fatalf("versão semeada: %+v", v)
	}
	files, _ := defaultrecipe.Files()
	names := map[string]bool{}
	for _, f := range files {
		names[f.Path] = true
	}
	for _, want := range []string{"Dockerfile", "compose.yaml", "app.py", "requirements.txt"} {
		if !names[want] {
			t.Errorf("arquivo inicial %s ausente", want)
		}
	}
	if names["AGENTS.md"] {
		t.Error("AGENTS.md nunca vem dos arquivos iniciais")
	}
	// exclusão pelo admin é respeitada: não semeia de novo
	_ = svc.Delete(ctx, org, "", list[0].ID)
	if ok, _ := seeder.EnsureDefault(ctx, org); ok {
		t.Fatal("a Receita padrão excluída não pode ressurgir")
	}
}

// "Não publicar": o destino é opcional, a origem continua obrigatória e um destino informado precisa existir.
func TestRecipeWithoutPublisher(t *testing.T) {
	e := newRecipeEnv(t)
	area, _ := e.areas.Create(e.ctx, e.org, "Financeiro")
	spec := e.spec("v1")
	spec.PublisherConnectionID = ""
	r, v1, err := e.svc.Create(e.ctx, e.org, "", "Só desenvolvimento", spec, []string{area.ID})
	if err != nil {
		t.Fatalf("receita sem destino deve valer: %v", err)
	}
	got, err := e.svc.Repo.GetVersion(e.ctx, v1.ID)
	if err != nil || got.PublisherConnectionID != "" || got.Publishes() {
		t.Fatalf("a versão gravada não deve ter destino: %+v %v", got, err)
	}
	if v2, err := e.svc.NewVersion(e.ctx, e.org, "", r.ID, e.spec("v2")); err != nil || !v2.Publishes() {
		t.Fatalf("a nova versão pode voltar a ter destino: %+v %v", v2, err)
	}

	noRepo := e.spec("")
	noRepo.RepoConnectionID = ""
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "Sem origem", noRepo, nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("a origem continua obrigatória: %v", err)
	}
	unknown := e.spec("")
	unknown.PublisherConnectionID = "nao-existe"
	if _, _, err := e.svc.Create(e.ctx, e.org, "", "Destino ruim", unknown, nil); !errors.Is(err, recipes.ErrInvalid) {
		t.Fatalf("destino informado precisa existir: %v", err)
	}
}
