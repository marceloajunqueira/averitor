package apps

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
)

// ErrFolderNotInArea indica uma pasta que não pertence à área de destino.
var ErrFolderNotInArea = errors.New("a pasta não pertence à área escolhida")

// RepoResolver devolve o adaptador de origem de uma conexão (providers.Registry).
type RepoResolver interface {
	Repo(ctx context.Context, orgID, connID string) (providers.RepoProvider, error)
}

// Mover move apps entre áreas e pastas.
type Mover struct {
	Apps    *Repo
	Areas   *areas.Repo
	Recipes *recipes.Repo
	Repos   RepoResolver
	// OnAreaChanged, se definido, roda para cada área afetada (sincroniza as equipes no provedor).
	OnAreaChanged func(ctx context.Context, orgID, areaID string)
	Audit         *audit.Recorder
}

// Move muda o app de pasta ou de área. Na troca de área o repositório passa para a organização da nova área
// (quando o provedor espelha áreas), o acesso passa a valer pelos membros da nova área e as duas equipes são
// sincronizadas. O app publicado continua respondendo: a chave de implantação e os webhooks acompanham o repositório.
func (m *Mover) Move(ctx context.Context, orgID, actorID, appID, areaID, folderID string) error {
	app, err := m.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	dest, err := m.Areas.Get(ctx, orgID, areaID)
	if err != nil {
		return err
	}
	if folderID != "" {
		f, err := m.Areas.GetFolder(ctx, orgID, folderID)
		if err != nil {
			return err
		}
		if f.AreaID != dest.ID {
			return ErrFolderNotInArea
		}
	}
	oldArea := app.AreaID
	if dest.ID != oldArea {
		avail, err := m.Recipes.ForArea(ctx, orgID, dest.ID)
		if err != nil {
			return err
		}
		ok := false
		for _, r := range avail {
			ok = ok || r.ID == app.RecipeID
		}
		if !ok {
			return ErrRecipeUnavailable
		}
		if err := m.transferRepo(ctx, orgID, app, dest); err != nil {
			return err
		}
	}
	if err := m.Apps.Move(ctx, app.ID, dest.ID, folderID); err != nil {
		return err
	}
	if m.Audit != nil {
		_ = m.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "app.move", TargetType: "app", TargetID: app.ID,
			Details: map[string]any{"fromArea": oldArea, "toArea": dest.ID, "folder": folderID}})
	}
	if m.OnAreaChanged != nil && dest.ID != oldArea {
		m.OnAreaChanged(ctx, orgID, oldArea)
		m.OnAreaChanged(ctx, orgID, dest.ID)
	}
	return nil
}

func (m *Mover) transferRepo(ctx context.Context, orgID string, app *App, dest *areas.Area) error {
	ver, err := m.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return err
	}
	repo, err := m.Repos.Repo(ctx, orgID, ver.RepoConnectionID)
	if err != nil {
		return err
	}
	if !repo.Capabilities().MirrorsAreas {
		return nil // o provedor não espelha áreas: o repositório não muda de lugar
	}
	var ref map[string]any
	if err := json.Unmarshal([]byte(app.RepoRef), &ref); err != nil {
		return err
	}
	str := func(k string) string { v, _ := ref[k].(string); return v }
	remote, err := repo.EnsureArea(ctx, providers.AreaRef{ID: dest.ID, Name: dest.Name, Slug: dest.Slug})
	if err != nil {
		return err
	}
	moved, err := repo.TransferRepo(ctx, providers.RemoteRepo{Owner: str("owner"), Name: str("repo"), SSHURL: str("sshUrl"), WebURL: str("webUrl"), DefaultBranch: str("branch")}, remote)
	if err != nil {
		return err
	}
	ref["org"], ref["teamId"], ref["owner"], ref["sshUrl"], ref["webUrl"] = remote.Org, remote.TeamID, moved.Owner, moved.SSHURL, moved.WebURL
	raw, _ := json.Marshal(ref)
	return m.Apps.SetRefs(ctx, app.ID, string(raw), app.PublisherRef, app.PublicURL)
}
