package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/craftero/craftero/internal/alerts"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/recipes"
)

// PublisherResolver devolve o destino de publicação de uma conexão (providers.Registry).
type PublisherResolver interface {
	Publisher(ctx context.Context, orgID, connID string) (providers.Publisher, error)
}

// PublicationTracker acompanha, depois de um push, o resultado da publicação no destino e o grava no app.
type PublicationTracker struct {
	Apps      *Repo
	Recipes   *recipes.Repo
	Providers PublisherResolver
	Alerts    *alerts.Service
	Poll      time.Duration // padrão 10 s
	Timeout   time.Duration // padrão 10 min
	Log       *slog.Logger
}

func (t *PublicationTracker) target(ctx context.Context, orgID, appID string) (*App, providers.Publisher, providers.RemoteApp, error) {
	app, err := t.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, nil, providers.RemoteApp{}, err
	}
	ver, err := t.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return nil, nil, providers.RemoteApp{}, err
	}
	pub, err := t.Providers.Publisher(ctx, orgID, ver.PublisherConnectionID)
	if err != nil {
		return nil, nil, providers.RemoteApp{}, err
	}
	var ref struct {
		UUID string `json:"appUuid"`
		Name string `json:"appName"`
	}
	if err := json.Unmarshal([]byte(app.PublisherRef), &ref); err != nil || ref.UUID == "" {
		return nil, nil, providers.RemoteApp{}, errors.New("o app ainda não tem publicação criada")
	}
	return app, pub, providers.RemoteApp{UUID: ref.UUID, Name: ref.Name}, nil
}

// Deploy pede ao destino uma nova publicação do app. O GitHub não chama o gancho de deploy do Coolify (ele não
// aceita o cabeçalho de autorização), então o Craftero o aciona ao receber o push.
func (t *PublicationTracker) Deploy(ctx context.Context, orgID, appID string) error {
	_, pub, remote, err := t.target(ctx, orgID, appID)
	if err != nil {
		return err
	}
	return pub.Deploy(ctx, remote)
}

// Track espera o resultado da publicação disparada por um push feito em since e atualiza o status do app
// (running, success ou failed). Falha gera o alerta publication_failed. Bloqueia até terminar: chame em goroutine.
func (t *PublicationTracker) Track(ctx context.Context, orgID, appID string, since time.Time) error {
	app, pub, remote, err := t.target(ctx, orgID, appID)
	if err != nil {
		return err
	}

	poll, timeout := t.Poll, t.Timeout
	if poll <= 0 {
		poll = 10 * time.Second
	}
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	marked := ""
	for {
		st, err := pub.LatestDeployment(ctx, remote)
		if err != nil {
			return fmt.Errorf("consultar publicação: %w", err)
		}
		newResult := st.Final() && st.FinishedAt.After(since)
		switch {
		case newResult:
			if err := t.Apps.SetPublication(ctx, appID, st.State); err != nil {
				return err
			}
			if st.State == "failed" && t.Alerts != nil {
				return t.Alerts.Create(ctx, alerts.Alert{
					OrgID: orgID, Kind: alerts.KindPublicationFailed, AppID: appID, Severity: alerts.SeverityHigh,
					MessageKey: "alert.publication_failed", Params: map[string]any{"app": app.Name},
				})
			}
			return nil
		case !st.Final() && st.State != "none" && marked != st.State:
			marked = st.State
			if err := t.Apps.SetPublicationInProgress(ctx, appID, st.State); err != nil {
				return err
			}
		}
		if time.Now().After(deadline) {
			return errors.New("a publicação não terminou a tempo")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}
