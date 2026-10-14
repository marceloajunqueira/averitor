package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/appaccess"
	"github.com/craftero/craftero/internal/appenv"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/gateway"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/publications"
	"github.com/craftero/craftero/internal/users"
)

// PublicationAPI expõe a gestão da publicação de cada app (spec 002): variáveis, progresso, histórico e logs.
// As rotas exigem o admin ou um membro da área do app com a gestão liberada (publication_mgmt_enabled).
type PublicationAPI struct {
	Apps  *apps.Repo
	Areas *areas.Repo
	Env   *appenv.Service
	Pubs  *publications.Service
	// Extra registra rotas de outras partes da gestão (acesso, ações de publicação) com o mesmo guard.
	Extra []func(mux *http.ServeMux, g Guards, a *PublicationAPI)
	// PushedBy devolve quem fez o push de uma publicação (opcional).
	PushedBy func(r *http.Request, pushID string) string
	// External (opcional) diz que o gateway não está em uso: o acesso é controlado por fora e o app aparece sem gestão.
	External func(ctx context.Context, orgID string) bool
	// Heartbeats (opcional) alimenta o indicador "recebendo tráfego" do gateway.
	Heartbeats *appaccess.Heartbeats
}

type appHandler func(w http.ResponseWriter, r *http.Request, app *apps.App)

// loadApp carrega o app da rota. Quem não é admin e não pertence à área recebe "proibido" (sem revelar se o app existe).
func (a *PublicationAPI) loadApp(w http.ResponseWriter, r *http.Request) (*apps.App, *users.User, bool) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return nil, nil, false
	}
	app, err := a.Apps.Get(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, apps.ErrNotFound) && u.Role != users.RoleAdmin {
			apierr.Write(w, apierr.Forbidden())
			return nil, nil, false
		}
		writeErr(w, err)
		return nil, nil, false
	}
	return app, u, true
}

// manager deixa passar o admin, o admin da área do app e o membro da área quando a gestão da publicação está liberada no app (FR-034).
func (a *PublicationAPI) manager(h appHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app, u, ok := a.loadApp(w, r)
		if !ok {
			return
		}
		if u.Role != users.RoleAdmin {
			member, err := a.Areas.IsMember(r.Context(), app.AreaID, u.ID)
			if err != nil {
				writeErr(w, err)
				return
			}
			allowed := member && app.PublicationMgmtEnabled
			if member && !allowed {
				if allowed, err = a.Areas.IsAdmin(r.Context(), app.AreaID, u.ID); err != nil {
					writeErr(w, err)
					return
				}
			}
			if !allowed {
				apierr.Write(w, apierr.Forbidden())
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r, app)
	})
}

// adminApp resolve o app da rota para rotas que o Guards.Admin já restringiu ao admin.
func (a *PublicationAPI) adminApp(h appHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app, _, ok := a.loadApp(w, r)
		if !ok {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r, app)
	})
}

// Mount registra as rotas.
func (a *PublicationAPI) Mount(mux *http.ServeMux, g Guards) {
	m := func(h appHandler) http.Handler { return g.Auth(a.manager(h)) }
	mux.Handle("GET /api/v1/apps/{id}/publication", m(a.summary))
	mux.Handle("GET /api/v1/apps/{id}/publication/env", m(a.envList))
	mux.Handle("POST /api/v1/apps/{id}/publication/env", m(a.envCreate))
	mux.Handle("PUT /api/v1/apps/{id}/publication/env/{name}", m(a.envUpdate))
	mux.Handle("DELETE /api/v1/apps/{id}/publication/env/{name}", m(a.envDelete))
	mux.Handle("POST /api/v1/apps/{id}/publication/env/apply", m(a.envApply))
	mux.Handle("GET /api/v1/apps/{id}/publication/drift", m(a.drift))
	mux.Handle("POST /api/v1/apps/{id}/publication/deploy", m(a.deploy))
	mux.Handle("POST /api/v1/apps/{id}/publication/restart", m(a.restart))
	mux.Handle("POST /api/v1/apps/{id}/publication/rollback", m(a.rollback))
	mux.Handle("POST /api/v1/apps/{id}/publication/unpin", m(a.unpin))
	mux.Handle("GET /api/v1/apps/{id}/publications", m(a.publicationList))
	mux.Handle("GET /api/v1/apps/{id}/publications/{pid}", m(a.publicationGet))
	mux.Handle("GET /api/v1/apps/{id}/publications/{pid}/log", m(a.publicationLog))
	mux.Handle("GET /api/v1/apps/{id}/publication/app-log", m(a.appLog))
	for _, extra := range a.Extra {
		extra(mux, g, a)
	}
}

// pubErr traduz erros da gestão da publicação para códigos da API.
func pubErr(w http.ResponseWriter, err error) {
	var missing *appenv.MissingError
	switch {
	case errors.As(err, &missing):
		apierr.Write(w, apierr.Conflict(apierr.CodeEnvMissingRequired, map[string]any{"names": missing.Names}))
	case errors.Is(err, appenv.ErrInvalidName):
		apierr.Write(w, apierr.BadRequest(apierr.CodeEnvInvalidName, nil))
	case errors.Is(err, appenv.ErrExists):
		apierr.Write(w, apierr.Conflict(apierr.CodeEnvExists, nil))
	case errors.Is(err, appenv.ErrDeclaredInUse):
		apierr.Write(w, apierr.Conflict(apierr.CodeEnvDeclaredInUse, nil))
	case errors.Is(err, appenv.ErrValueTooLong):
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, map[string]any{"field": "value"}))
	case errors.Is(err, appenv.ErrNotFound), errors.Is(err, publications.ErrNotFound), errors.Is(err, publications.ErrNoLog):
		apierr.Write(w, apierr.NotFound())
	case errors.Is(err, publications.ErrInProgress):
		apierr.Write(w, apierr.Conflict(apierr.CodePublicationInProgress, nil))
	case errors.Is(err, publications.ErrPinned):
		apierr.Write(w, apierr.Conflict(apierr.CodePublicationPinned, nil))
	case errors.Is(err, publications.ErrNotRollbackable):
		apierr.Write(w, apierr.Conflict(apierr.CodePublicationNotRollbackable, nil))
	case errors.Is(err, publications.ErrCapability):
		apierr.Write(w, apierr.New(http.StatusNotFound, apierr.CodePublicationNoCapability, nil))
	case errors.Is(err, publications.ErrNoPublication):
		apierr.Write(w, apierr.Conflict(apierr.CodePublicationNotCreated, nil))
	default:
		writeErr(w, err)
	}
}

// ---- DTOs ----

type stageDTO struct {
	Stage string `json:"stage"`
	At    string `json:"at"`
}

type publicationDTO struct {
	ID            string     `json:"id"`
	Source        string     `json:"source"`
	Commit        string     `json:"commit,omitempty"`
	Message       string     `json:"message,omitempty"`
	State         string     `json:"state"`
	Stage         string     `json:"stage"`
	FailedStage   string     `json:"failedStage,omitempty"`
	Active        bool       `json:"active"`
	StartedAt     string     `json:"startedAt"`
	FinishedAt    string     `json:"finishedAt,omitempty"`
	Stages        []stageDTO `json:"stages,omitempty"`
	LogTruncated  bool       `json:"logTruncated,omitempty"`
	PushedBy      string     `json:"pushedBy,omitempty"`
	HasStoredLog  bool       `json:"hasStoredLog,omitempty"`
	CreatedByUser string     `json:"createdBy,omitempty"`
}

func (a *PublicationAPI) pubDTO(r *http.Request, p *publications.Publication, withStages bool) *publicationDTO {
	if p == nil {
		return nil
	}
	d := &publicationDTO{
		ID: p.ID, Source: p.Source, Commit: p.CommitSHA, Message: p.CommitMessage, State: p.State, Stage: p.Stage, FailedStage: p.FailedStage,
		Active: p.Active, StartedAt: p.StartedAt, FinishedAt: p.FinishedAt, LogTruncated: p.LogTruncated, HasStoredLog: p.LogTail != "", CreatedByUser: p.CreatedBy,
	}
	if withStages {
		for _, s := range p.Stages {
			d.Stages = append(d.Stages, stageDTO{Stage: s.Stage, At: s.At})
		}
	}
	if p.PushID != "" && a.PushedBy != nil {
		d.PushedBy = a.PushedBy(r, p.PushID)
	}
	return d
}

type capsDTO struct {
	Envs          bool `json:"envs"`
	Restart       bool `json:"restart"`
	AppLogs       bool `json:"appLogs"`
	PinnedCommit  bool `json:"pinnedCommit"`
	DeploymentLog bool `json:"deploymentLog"`
}

type summaryDTO struct {
	State          string          `json:"state"`
	Address        string          `json:"address"`
	Visibility     string          `json:"visibility"`
	PinnedCommit   string          `json:"pinnedCommit,omitempty"`
	MgmtEnabled    bool            `json:"publicationMgmtEnabled"`
	PendingChanges int             `json:"pendingChanges"`
	Latest         *publicationDTO `json:"latest,omitempty"`
	Active         *publicationDTO `json:"active,omitempty"`
	Capabilities   capsDTO         `json:"capabilities"`
	Gateway        *gatewayDTO     `json:"gateway,omitempty"`
}

// gatewayDTO diz se o gateway atendeu o host do app nos últimos 10 minutos (só visibilidade protegida ou pública).
type gatewayDTO struct {
	ReceivingTraffic bool `json:"receivingTraffic"`
}

func (a *PublicationAPI) summary(w http.ResponseWriter, r *http.Request, app *apps.App) {
	sum, err := a.Pubs.SimpleState(r.Context(), app)
	if err != nil {
		pubErr(w, err)
		return
	}
	pending, err := a.Env.PendingCount(r.Context(), app.ID)
	if err != nil {
		pubErr(w, err)
		return
	}
	out := summaryDTO{State: sum.State, Address: app.PublicURL, Visibility: app.Visibility, PinnedCommit: app.PinnedCommit,
		MgmtEnabled: app.PublicationMgmtEnabled, PendingChanges: pending, Latest: a.pubDTO(r, sum.Latest, true), Active: a.pubDTO(r, sum.Active, false)}
	if t, err := a.Pubs.Targets.ForApp(r.Context(), app); err == nil {
		c := t.Publisher.Capabilities()
		out.Capabilities = capsDTO{Envs: c.Envs, Restart: c.Restart, AppLogs: c.AppLogs, PinnedCommit: c.PinnedCommit, DeploymentLog: c.DeploymentLog}
	}
	if a.External != nil && a.External(r.Context(), app.OrgID) {
		out.Visibility = apps.VisibilityUnmanaged
		out.Gateway = nil
		apierr.WriteJSON(w, http.StatusOK, out)
		return
	}
	if a.Heartbeats != nil && (app.Visibility == apps.VisibilityProtected || app.Visibility == apps.VisibilityPublic) {
		out.Gateway = &gatewayDTO{ReceivingTraffic: a.Heartbeats.Receiving(gateway.HostOf(app.PublicURL), 10*time.Minute)}
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

// ---- variáveis ----

type envListDTO struct {
	Vars           []appenv.VarView `json:"vars"`
	PendingChanges int              `json:"pendingChanges"`
}

func (a *PublicationAPI) envList(w http.ResponseWriter, r *http.Request, app *apps.App) {
	// a leitura do compose.yaml é melhor esforço: se falhar, a lista guardada continua válida
	_, _ = a.Env.Detect(r.Context(), app.OrgID, app.ID)
	vars, pending, err := a.Env.View(r.Context(), app.OrgID, app.ID)
	if err != nil {
		pubErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, envListDTO{Vars: vars, PendingChanges: pending})
}

func (a *PublicationAPI) envCreate(w http.ResponseWriter, r *http.Request, app *apps.App) {
	var in struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		IsSecret bool   `json:"isSecret"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Env.Create(r.Context(), app.OrgID, actorOf(r), app.ID, in.Name, in.Value, in.IsSecret); err != nil {
		pubErr(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *PublicationAPI) envUpdate(w http.ResponseWriter, r *http.Request, app *apps.App) {
	var in struct {
		Value    *string `json:"value"`
		IsSecret *bool   `json:"isSecret"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Env.Set(r.Context(), app.OrgID, actorOf(r), app.ID, r.PathValue("name"), in.Value, in.IsSecret); err != nil {
		pubErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *PublicationAPI) envDelete(w http.ResponseWriter, r *http.Request, app *apps.App) {
	if err := a.Env.Delete(r.Context(), app.OrgID, actorOf(r), app.ID, r.PathValue("name")); err != nil {
		pubErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *PublicationAPI) envApply(w http.ResponseWriter, r *http.Request, app *apps.App) {
	pub, err := a.Env.Apply(r.Context(), app.OrgID, actorOf(r), app.ID)
	if err != nil {
		pubErr(w, err)
		return
	}
	if pub == nil {
		apierr.WriteJSON(w, http.StatusOK, map[string]any{"publicationId": nil})
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, map[string]any{"publicationId": pub.ID})
}

func (a *PublicationAPI) drift(w http.ResponseWriter, r *http.Request, app *apps.App) {
	items, err := a.Env.Drift(r.Context(), app.OrgID, app.ID)
	if err != nil {
		pubErr(w, err)
		return
	}
	if items == nil {
		items = []appenv.DriftItem{}
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"drift": len(items) > 0, "items": items})
}

// ---- ações de publicação ----

func (a *PublicationAPI) accepted(w http.ResponseWriter, pub *publications.Publication, err error) {
	if err != nil {
		pubErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, map[string]any{"publicationId": pub.ID})
}

func (a *PublicationAPI) deploy(w http.ResponseWriter, r *http.Request, app *apps.App) {
	pub, err := a.Pubs.Deploy(r.Context(), app.OrgID, actorOf(r), app.ID)
	a.accepted(w, pub, err)
}

func (a *PublicationAPI) restart(w http.ResponseWriter, r *http.Request, app *apps.App) {
	pub, err := a.Pubs.Restart(r.Context(), app.OrgID, actorOf(r), app.ID)
	a.accepted(w, pub, err)
}

func (a *PublicationAPI) rollback(w http.ResponseWriter, r *http.Request, app *apps.App) {
	var in struct {
		PublicationID string `json:"publicationId"`
		Confirm       bool   `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.PublicationID == "" || !in.Confirm {
		apierr.Write(w, apierr.BadRequest("", map[string]any{"field": "confirm"}))
		return
	}
	pub, err := a.Pubs.Rollback(r.Context(), app.OrgID, actorOf(r), app.ID, in.PublicationID)
	a.accepted(w, pub, err)
}

func (a *PublicationAPI) unpin(w http.ResponseWriter, r *http.Request, app *apps.App) {
	pub, err := a.Pubs.Unpin(r.Context(), app.OrgID, actorOf(r), app.ID)
	a.accepted(w, pub, err)
}

// ---- publicações ----

func (a *PublicationAPI) publicationList(w http.ResponseWriter, r *http.Request, app *apps.App) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := a.Pubs.List(r.Context(), app.ID, limit)
	if err != nil {
		pubErr(w, err)
		return
	}
	out := make([]*publicationDTO, 0, len(list))
	for i := range list {
		out = append(out, a.pubDTO(r, &list[i], false))
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (a *PublicationAPI) publicationGet(w http.ResponseWriter, r *http.Request, app *apps.App) {
	p, err := a.Pubs.Repo.Get(r.Context(), app.ID, r.PathValue("pid"))
	if err != nil {
		pubErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, a.pubDTO(r, p, true))
}

func (a *PublicationAPI) publicationLog(w http.ResponseWriter, r *http.Request, app *apps.App) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	page, err := a.Pubs.ReadLog(r.Context(), app.OrgID, app.ID, r.PathValue("pid"), offset)
	if err != nil {
		var pe *providers.Error
		if errors.As(err, &pe) && pe.Code == providers.CodeNotFound {
			err = publications.ErrNoLog
		}
		pubErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"text": page.Text, "nextOffset": page.Next, "done": page.Done, "truncated": page.Truncated, "source": page.Source})
}

func (a *PublicationAPI) appLog(w http.ResponseWriter, r *http.Request, app *apps.App) {
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	text, err := a.Pubs.AppLog(r.Context(), app.OrgID, app.ID, lines)
	if err != nil {
		pubErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"text": text})
}
