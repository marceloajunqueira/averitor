package apps

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
)

func TestApplyRecipeUpdatesOnlyWhenCompatible(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	cs := connections.New(d, sl, nil)
	repo, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	repo2, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "github", Name: "gh"})
	pub, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	ar := areas.NewRepo(d)
	area, _ := ar.Create(ctx, org, "Financeiro")
	rr := recipes.NewRepo(d)
	spec := recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: "v1"}
	r1, v1, _ := rr.Create(ctx, org, "A", spec)
	spec2 := recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: "outra", ApprovalPolicy: recipes.ApprovalFull}
	r2, _, _ := rr.Create(ctx, org, "B", spec2)
	rOther, _, _ := rr.Create(ctx, org, "C", recipes.VersionSpec{RepoConnectionID: repo2.ID, PublisherConnectionID: pub.ID})
	for _, id := range []string{r1.ID, r2.ID, rOther.ID} {
		_ = rr.SetAreas(ctx, id, []string{area.ID})
	}
	_ = rr.SetAreas(ctx, r2.ID, []string{area.ID})
	hidden, _, _ := rr.Create(ctx, org, "Oculta", spec)

	ap := NewRepo(d)
	app := &App{OrgID: org, AreaID: area.ID, RecipeID: r1.ID, RecipeVersionID: v1.ID, Name: "orcamento"}
	if err := ap.Create(ctx, app); err != nil {
		t.Fatal(err)
	}
	u := &RecipeUpdater{Apps: ap, Recipes: rr}

	// nova versão da mesma Receita
	nv, _ := rr.AddVersion(ctx, r1.ID, recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: "v2"})
	got, err := u.Apply(ctx, org, "", app.ID, r1.ID)
	if err != nil || got.ID != nv.ID {
		t.Fatalf("mesma receita: %+v %v", got, err)
	}
	// outra Receita compatível
	if got, err = u.Apply(ctx, org, "", app.ID, r2.ID); err != nil || got.ApprovalPolicy != recipes.ApprovalFull {
		t.Fatalf("outra receita: %+v %v", got, err)
	}
	if cur, _ := ap.Get(ctx, org, app.ID); cur.RecipeID != r2.ID {
		t.Fatalf("app não foi atualizado: %+v", cur)
	}
	if _, err := u.Apply(ctx, org, "", app.ID, rOther.ID); !errors.Is(err, ErrRecipeIncompatible) {
		t.Fatalf("outra origem: %v", err)
	}
	if _, err := u.Apply(ctx, org, "", app.ID, hidden.ID); !errors.Is(err, ErrRecipeUnavailable) {
		t.Fatalf("receita fora da área: %v", err)
	}
	if _, err := u.Apply(ctx, org, "", "nao-existe", r1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("app inexistente: %v", err)
	}
}

func TestNewVersionWithAnotherAgentOnlyAppliesOnRequestAndAuditsTheAgents(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	cs := connections.New(d, sl, nil)
	repo, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	pub, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	area, _ := areas.NewRepo(d).Create(ctx, org, "Financeiro")
	rr := recipes.NewRepo(d)
	spec := recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: "v1"}
	r1, v1, _ := rr.Create(ctx, org, "A", spec)
	_ = rr.SetAreas(ctx, r1.ID, []string{area.ID})
	ap := NewRepo(d)
	var apps []*App
	for _, name := range []string{"um", "dois"} {
		a := &App{OrgID: org, AreaID: area.ID, RecipeID: r1.ID, RecipeVersionID: v1.ID, Name: name}
		if err := ap.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		apps = append(apps, a)
	}

	spec.EditorConfig = `{"agent":"opencode"}`
	v2, err := rr.AddVersion(ctx, r1.ID, spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		if cur, _ := ap.Get(ctx, org, a.ID); cur.RecipeVersionID != v1.ID {
			t.Fatalf("salvar a versão não pode alterar o app %s", a.Name)
		}
	}

	u := &RecipeUpdater{Apps: ap, Recipes: rr, Audit: audit.New(d)}
	if _, next, err := u.Check(ctx, org, apps[0].ID, r1.ID); err != nil || next.ID != v2.ID {
		t.Fatalf("Check = %+v %v", next, err)
	}
	if cur, _ := ap.Get(ctx, org, apps[0].ID); cur.RecipeVersionID != v1.ID {
		t.Fatal("Check não aplica")
	}
	if _, err := u.Apply(ctx, org, "", apps[0].ID, r1.ID); err != nil {
		t.Fatal(err)
	}
	if cur, _ := ap.Get(ctx, org, apps[0].ID); cur.RecipeVersionID != v2.ID {
		t.Fatal("Apply deve apontar o app para a versão nova")
	}
	if other, _ := ap.Get(ctx, org, apps[1].ID); other.RecipeVersionID != v1.ID {
		t.Fatal("os outros apps seguem na versão antiga")
	}
	var details string
	if err := d.Read.QueryRow(`SELECT details FROM audit_log WHERE action='app.recipe'`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"fromAgent":"zoo-code"`, `"toAgent":"opencode"`, `"fromVersion":1`, `"toVersion":2`} {
		if !strings.Contains(details, want) {
			t.Errorf("auditoria sem %s: %s", want, details)
		}
	}
	// voltar ao agente anterior: a versão 1 continua existindo e pode ser reaplicada por uma nova versão igual
	if AgentOf(v1) != recipes.AgentZoo || AgentOf(v2) != recipes.AgentOpenCode {
		t.Fatalf("AgentOf = %s/%s", AgentOf(v1), AgentOf(v2))
	}
}
