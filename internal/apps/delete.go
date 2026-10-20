package apps

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
)

// ErrNotConfirmed indica exclusão sem a confirmação explícita do admin.
var ErrNotConfirmed = &confirmError{}

type confirmError struct{}

func (*confirmError) Error() string { return "a exclusão precisa de confirmação" }
func (*confirmError) APIError() *apierr.Error {
	return apierr.BadRequest("app.delete_not_confirmed", nil)
}

// DeleteOptions são as escolhas do admin ao excluir um app.
type DeleteOptions struct {
	KeepRepo        bool
	KeepPublication bool
	Confirm         bool
}

// WorkspaceRemover desliga o ambiente e apaga o diretório do app (workspaces.Service e docker.Client).
type WorkspaceRemover interface {
	Stop(ctx context.Context, orgID, actorID, appID, reason string) error
	RemoveDataDir(ctx context.Context, appID string) error
}

// PublisherResolver devolve o destino de publicação de uma conexão (providers.Registry).
type PublisherResolver interface {
	Publisher(ctx context.Context, orgID, connID string) (providers.Publisher, error)
}

// Deleter exclui apps.
type Deleter struct {
	Apps      *Repo
	Recipes   *recipes.Repo
	Repos     RepoResolver
	Publisher PublisherResolver
	Workspace WorkspaceRemover
	Audit     *audit.Recorder
	// Queue e Alerts: com fila, Enqueue exclui em segundo plano e uma falha vira alerta para o admin.
	Queue  *jobs.Queue
	Alerts *alerts.Service
	// AccessRemover (opcional) tira a proteção do app do provedor de acesso, junto com a publicação, antes de ele sumir do banco.
	AccessRemover func(ctx context.Context, orgID, appID string) error
}

// Enqueue valida o pedido e põe a exclusão na fila, devolvendo na hora; a exclusão (que fala com o Docker, o
// destino de publicação e o repositório) roda em segundo plano e, se falhar, o app permanece e um alerta avisa.
func (d *Deleter) Enqueue(ctx context.Context, orgID, actorID, appID string, opt DeleteOptions) error {
	if !opt.Confirm {
		return ErrNotConfirmed
	}
	app, err := d.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	d.Queue.SubmitFor(orgID, jobs.ClassDelete, appID, func(ctx context.Context) error {
		err := d.Delete(ctx, orgID, actorID, appID, opt)
		if err != nil {
			slog.Warn("não foi possível excluir o app", "app", app.Name, "err", err)
			d.alertFailure(context.WithoutCancel(ctx), orgID, app, err)
		}
		return err
	})
	return nil
}

func (d *Deleter) alertFailure(ctx context.Context, orgID string, app *App, err error) {
	if d.Alerts == nil {
		return
	}
	reason := providers.Redact(err.Error())
	if len(reason) > 300 {
		reason = reason[:300] + "…"
	}
	_ = d.Alerts.Create(ctx, alerts.Alert{
		OrgID: orgID, Kind: alerts.KindProviderError, AppID: app.ID, Severity: alerts.SeverityHigh,
		MessageKey: "alert.app_delete_failed", Params: map[string]any{"app": app.Name, "reason": reason},
	})
}

// Delete exclui o app: desliga o ambiente, remove a publicação e o repositório (a menos que o admin escolha manter),
// apaga o diretório do app e, por fim, o registro. Cada etapa é idempotente: se algo falhar, o app permanece e o
// admin pode repetir a exclusão sem duplicar nem perder nada.
func (d *Deleter) Delete(ctx context.Context, orgID, actorID, appID string, opt DeleteOptions) error {
	if !opt.Confirm {
		return ErrNotConfirmed
	}
	app, err := d.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	ver, err := d.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return err
	}
	// app cuja criação parou antes do ambiente ficar pronto não tem contêiner: excluir não pode depender do Docker
	ws, wsErr := d.Apps.WorkspaceByApp(ctx, app.ID)
	neverPrepared := wsErr == nil && ws.State == StatePreparing
	if !neverPrepared {
		if err := d.Workspace.Stop(ctx, orgID, actorID, app.ID, "delete"); err != nil {
			return err
		}
	}
	if !opt.KeepPublication {
		var ref struct {
			UUID string `json:"appUuid"`
			Name string `json:"appName"`
		}
		if json.Unmarshal([]byte(app.PublisherRef), &ref) == nil && ref.UUID != "" && ver.Publishes() {
			pub, err := d.Publisher.Publisher(ctx, orgID, ver.PublisherConnectionID)
			if err != nil {
				return err
			}
			if err := pub.DeleteApp(ctx, providers.RemoteApp{UUID: ref.UUID, Name: ref.Name}); err != nil {
				return err
			}
		}
	}
	// com a publicação mantida o app segue no ar, então a proteção dele no provedor de acesso também fica
	if d.AccessRemover != nil && !opt.KeepPublication {
		if err := d.AccessRemover(ctx, orgID, app.ID); err != nil {
			return err
		}
	}
	if !opt.KeepRepo {
		var ref struct {
			Owner string `json:"owner"`
			Repo  string `json:"repo"`
		}
		if json.Unmarshal([]byte(app.RepoRef), &ref) == nil && ref.Repo != "" {
			repo, err := d.Repos.Repo(ctx, orgID, ver.RepoConnectionID)
			if err != nil {
				return err
			}
			if err := repo.DeleteRepo(ctx, providers.RemoteRepo{Owner: ref.Owner, Name: ref.Repo}); err != nil {
				return err
			}
		}
	}
	if err := d.Workspace.RemoveDataDir(ctx, app.ID); err != nil && !neverPrepared {
		return err
	}
	if err := d.Apps.Delete(ctx, orgID, app.ID); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if d.Audit != nil {
		_ = d.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "app.delete", TargetType: "app", TargetID: app.ID,
			Details: map[string]any{"name": app.Name, "keepRepo": opt.KeepRepo, "keepPublication": opt.KeepPublication}})
	}
	return nil
}
