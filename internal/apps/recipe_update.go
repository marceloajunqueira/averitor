package apps

import (
	"context"
	"errors"
	"fmt"

	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/recipes"
)

var (
	// ErrRecipeUnavailable indica que a Receita não está disponível para a área do app.
	ErrRecipeUnavailable = errors.New("a receita não está disponível para a área do app")
	// ErrRecipeIncompatible indica que a Receita usaria outro repositório ou destino de publicação;
	// trocar de Receita só altera instruções da IA, editor, aprovação e recursos (FR-008).
	ErrRecipeIncompatible = errors.New("a receita usa outra origem ou outro destino de publicação")
)

// RecipeUpdater troca ou atualiza a Receita de um app existente.
type RecipeUpdater struct {
	Apps    *Repo
	Recipes *recipes.Repo
	Audit   *audit.Recorder
}

// Apply aponta o app para a versão mais recente da Receita indicada (a mesma Receita, com nova versão,
// ou outra). O ambiente em execução usa a nova configuração no próximo início.
func (u *RecipeUpdater) Apply(ctx context.Context, orgID, actorID, appID, recipeID string) (*recipes.Version, error) {
	_, cur, next, err := u.resolve(ctx, orgID, appID, recipeID)
	if err != nil {
		return nil, err
	}
	if err := u.Apps.SetRecipeVersion(ctx, appID, recipeID, next.ID); err != nil {
		return nil, err
	}
	if u.Audit != nil {
		_ = u.Audit.Record(ctx, audit.Entry{
			OrgID: orgID, ActorID: actorID, Action: "app.recipe", TargetType: "app", TargetID: appID,
			Details: map[string]any{
				"recipeId": recipeID, "version": next.Version, "approvalPolicy": next.ApprovalPolicy,
				"fromVersion": cur.Version, "toVersion": next.Version, "fromAgent": AgentOf(cur), "toAgent": AgentOf(next),
			},
		})
	}
	return next, nil
}

// Check roda as mesmas verificações de Apply sem aplicar e devolve o app e a versão que seria aplicada.
func (u *RecipeUpdater) Check(ctx context.Context, orgID, appID, recipeID string) (*App, *recipes.Version, error) {
	app, _, next, err := u.resolve(ctx, orgID, appID, recipeID)
	return app, next, err
}

// AgentOf devolve o agente de código da versão (o padrão quando a versão não diz).
func AgentOf(v *recipes.Version) string {
	if cfg, err := recipes.ParseEditorConfig(v.EditorConfig); err == nil {
		return cfg.Agent
	}
	return recipes.AgentZoo
}

func (u *RecipeUpdater) resolve(ctx context.Context, orgID, appID, recipeID string) (*App, *recipes.Version, *recipes.Version, error) {
	app, err := u.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := u.Recipes.Get(ctx, orgID, recipeID); err != nil {
		return nil, nil, nil, err
	}
	avail, err := u.Recipes.ForArea(ctx, orgID, app.AreaID)
	if err != nil {
		return nil, nil, nil, err
	}
	ok := false
	for _, r := range avail {
		ok = ok || r.ID == recipeID
	}
	if !ok {
		return nil, nil, nil, ErrRecipeUnavailable
	}
	cur, err := u.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return nil, nil, nil, err
	}
	next, err := u.Recipes.LatestVersion(ctx, recipeID)
	if err != nil {
		return nil, nil, nil, err
	}
	if next.RepoConnectionID != cur.RepoConnectionID || next.PublisherConnectionID != cur.PublisherConnectionID {
		return nil, nil, nil, fmt.Errorf("%w", ErrRecipeIncompatible)
	}
	return app, cur, next, nil
}
