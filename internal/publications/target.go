package publications

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/recipes"
)

// ErrNoPublication indica que o app ainda não tem aplicação criada no destino de publicação.
var ErrNoPublication = errors.New("o app ainda não tem publicação criada")

// Providers entrega os adaptadores de uma conexão (providers.Registry).
type Providers interface {
	Repo(ctx context.Context, orgID, connID string) (providers.RepoProvider, error)
	Publisher(ctx context.Context, orgID, connID string) (providers.Publisher, error)
}

// Target reúne o que é preciso para falar com o destino de publicação e com o repositório de um app.
type Target struct {
	App        *apps.App
	Publisher  providers.Publisher
	Remote     providers.RemoteApp
	Repo       providers.RepoProvider
	RemoteRepo providers.RemoteRepo
	// PublishedBranch é o ramo que o destino publica (o padrão do repositório).
	PublishedBranch string
}

// Resolver encontra o destino e o repositório de um app a partir da Receita.
type Resolver struct {
	Apps      *apps.Repo
	Recipes   *recipes.Repo
	Providers Providers
}

// Resolve devolve o alvo de um app da organização.
func (r *Resolver) Resolve(ctx context.Context, orgID, appID string) (*Target, error) {
	app, err := r.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	return r.ForApp(ctx, app)
}

// ForApp devolve o alvo de um app já carregado.
func (r *Resolver) ForApp(ctx context.Context, app *apps.App) (*Target, error) {
	ver, err := r.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return nil, err
	}
	var pref struct {
		UUID string `json:"appUuid"`
		Name string `json:"appName"`
	}
	if err := json.Unmarshal([]byte(app.PublisherRef), &pref); err != nil || pref.UUID == "" {
		return nil, ErrNoPublication
	}
	pub, err := r.Providers.Publisher(ctx, app.OrgID, ver.PublisherConnectionID)
	if err != nil {
		return nil, err
	}
	t := &Target{App: app, Publisher: pub, Remote: providers.RemoteApp{UUID: pref.UUID, Name: pref.Name}}

	var rref struct {
		Owner  string `json:"owner"`
		Repo   string `json:"repo"`
		SSHURL string `json:"sshUrl"`
		WebURL string `json:"webUrl"`
		Branch string `json:"branch"`
	}
	_ = json.Unmarshal([]byte(app.RepoRef), &rref)
	t.RemoteRepo = providers.RemoteRepo{Owner: rref.Owner, Name: rref.Repo, SSHURL: rref.SSHURL, WebURL: rref.WebURL, DefaultBranch: rref.Branch}
	t.PublishedBranch = rref.Branch
	if t.PublishedBranch == "" {
		t.PublishedBranch = "main"
	}
	if rref.Repo != "" {
		if repo, err := r.Providers.Repo(ctx, app.OrgID, ver.RepoConnectionID); err == nil {
			t.Repo = repo
		}
	}
	return t, nil
}
