package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
)

// VersionLoader devolve a versão da Receita de um app (recipes.Repo.GetVersion).
type VersionLoader func(ctx context.Context, versionID string) (*recipes.Version, error)

// ResyncResult diz o que o reenvio fez por app.
type ResyncResult struct {
	Done int
	// Pending lista os apps cujos webhooks não puderam ser recriados (nome e motivo); os demais seguem normalmente.
	Pending []string
}

// ResyncWebhooks recria os webhooks de Git e os ganchos de publicação de cada app do tenant com os endereços atuais
// (d.PublicURL). Serve depois de importar uma instalação: os webhooks antigos apontam para o endereço da origem. Reexecuta a
// etapa idempotente "webhooks" do provisionamento a partir do que o app já guarda (repositório e destino), sem tocar em mais
// nada, e continua mesmo que um app falhe. Os webhooks antigos não são apagados (a origem pode continuar em uso por alguns dias).
func (d *StepDeps) ResyncWebhooks(ctx context.Context, orgID string, versions VersionLoader) (*ResyncResult, error) {
	list, err := d.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	res := &ResyncResult{Pending: []string{}}
	for i := range list {
		app := &list[i]
		env, err := d.resyncEnv(ctx, orgID, app, versions)
		if errors.Is(err, errNoRepo) {
			continue
		}
		if err == nil {
			_, err = d.webhooks(ctx, env)
		}
		if err != nil {
			res.Pending = append(res.Pending, fmt.Sprintf("%s: %v", app.Name, err))
			continue
		}
		res.Done++
	}
	return res, nil
}

var errNoRepo = errors.New("app sem repositório")

// resyncEnv reconstrói o que a etapa "webhooks" lê: o repositório e o app no destino, vindos do próprio app.
func (d *StepDeps) resyncEnv(ctx context.Context, orgID string, app *apps.App, versions VersionLoader) (*Env, error) {
	var repo struct {
		Owner  string `json:"owner"`
		Repo   string `json:"repo"`
		SSHURL string `json:"sshUrl"`
		WebURL string `json:"webUrl"`
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal([]byte(app.RepoRef), &repo); err != nil || repo.Repo == "" {
		return nil, errNoRepo
	}
	var pub struct {
		UUID string `json:"appUuid"`
		Name string `json:"appName"`
	}
	_ = json.Unmarshal([]byte(app.PublisherRef), &pub)
	ver, err := versions(ctx, app.RecipeVersionID)
	if err != nil {
		return nil, fmt.Errorf("ler a Receita: %w", err)
	}
	return &Env{OrgID: orgID, App: app, Version: ver, Outputs: map[string]map[string]any{
		StepRepo:    {"owner": repo.Owner, "repo": repo.Repo, "sshUrl": repo.SSHURL, "webUrl": repo.WebURL, "branch": repo.Branch},
		StepPublish: {"appUuid": pub.UUID, "appName": pub.Name},
	}}, nil
}
