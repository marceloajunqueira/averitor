package apps

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/connections"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/secrets"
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
