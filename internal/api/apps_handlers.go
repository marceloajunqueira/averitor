package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/workspaces"
)

// AppsAPI expõe a criação e a consulta de apps e do provisionamento (admin).
type AppsAPI struct {
	Svc    *apps.Service
	Areas  *areas.Repo
	Engine *provisioning.Engine
	// External (opcional) diz que o gateway não está em uso: os apps aparecem sem gestão de acesso.
	External func(ctx context.Context, orgID string) bool
	// Lock, se definido, informa quem está com o editor aberto.
	Lock *workspaces.Lock
	// DisplayState (opcional) troca o estado gravado pelo mostrado: um ambiente que subiu mas ainda não atende aparece como ligando.
	DisplayState func(ctx context.Context, app *apps.App, ws *apps.Workspace) string
	// KeyAreas diz se a chave de IA está ligada à área; o admin de área só usa chaves da área dele (aikeys.Service).
	KeyAreas interface {
		UsableInArea(ctx context.Context, keyID, areaID string) (bool, error)
	}
	// HostMemory lê a memória do servidor (padrão: /proc/meminfo); serve para recusar um limite maior que a memória física.
	HostMemory func() (total, available uint64, err error)
}

type appDTO struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	AreaID                 string `json:"areaId"`
	AreaName               string `json:"areaName"`
	FolderID               string `json:"folderId,omitempty"`
	AIKeyID                string `json:"aiKeyId,omitempty"`
	RecipeID               string `json:"recipeId"`
	Agent                  string `json:"agent"`
	PublicURL              string `json:"publicUrl"`
	TerminalEnabled        bool   `json:"terminalEnabled"`
	PublicationMgmtEnabled bool   `json:"publicationMgmtEnabled"`
	// MemoryMB e DiskMB são os limites próprios do app (0 = segue a Receita).
	MemoryMB              int                   `json:"memoryMB"`
	DiskMB                int                   `json:"diskMB"`
	Visibility            string                `json:"visibility"`
	PinnedCommit          string                `json:"pinnedCommit,omitempty"`
	WorkspaceState        string                `json:"workspaceState"`
	InUseBy               string                `json:"inUseBy,omitempty"`
	LastPublicationStatus string                `json:"lastPublicationStatus"`
	LastPublicationAt     string                `json:"lastPublicationAt,omitempty"`
	CreatedAt             string                `json:"createdAt"`
	Run                   *provisioning.RunView `json:"run,omitempty"`
	Activity              *jobs.Activity        `json:"activity,omitempty"`
}

// Mount registra as rotas.
func (a *AppsAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/apps", g.Manager(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/apps", g.Manager(http.HandlerFunc(a.create)))
	mux.Handle("GET /api/v1/apps/{id}", g.AppManager(http.HandlerFunc(a.get)))
	mux.Handle("PATCH /api/v1/apps/{id}", g.AppManager(http.HandlerFunc(a.patch)))
	mux.Handle("POST /api/v1/apps/{id}/retry", g.AppManager(http.HandlerFunc(a.retry)))
	// só quem opera a plataforma (no standalone, o admin) muda a memória e o disco de um app: no multi-tenant isso tiraria
	// capacidade dos outros tenants, e os limites por tenant ainda não existem
	mux.Handle("PUT /api/v1/apps/{id}/resources", g.Platform(http.HandlerFunc(a.resources)))
	mux.Handle("GET /api/v1/runs/{runId}", g.Manager(http.HandlerFunc(a.run)))
	mux.Handle("GET /api/v1/apps/{id}/log", g.AppManager(http.HandlerFunc(a.log)))
}

func (a *AppsAPI) dto(r *http.Request, app apps.App, areaNames map[string]string, withRun bool) (appDTO, error) {
	d := appDTO{
		ID: app.ID, Name: app.Name, AreaID: app.AreaID, AreaName: areaNames[app.AreaID], FolderID: app.FolderID, AIKeyID: app.AIKeyID, RecipeID: app.RecipeID,
		PublicURL: app.PublicURL, TerminalEnabled: app.TerminalEnabled, PublicationMgmtEnabled: app.PublicationMgmtEnabled,
		MemoryMB: app.MemoryMB, DiskMB: app.DiskMB,
		Visibility: app.Visibility, PinnedCommit: app.PinnedCommit, LastPublicationStatus: app.LastPublicationStatus,
		LastPublicationAt: app.LastPublicationAt, CreatedAt: app.CreatedAt,
	}
	if a.External != nil && a.External(r.Context(), app.OrgID) {
		d.Visibility = apps.VisibilityUnmanaged
	}
	ws, err := a.Svc.Repo.WorkspaceByApp(r.Context(), app.ID)
	if err == nil {
		d.WorkspaceState = ws.State
		if a.DisplayState != nil {
			d.WorkspaceState = a.DisplayState(r.Context(), &app, ws)
		}
		if a.Lock != nil {
			if h, err := a.Lock.Current(r.Context(), ws.ID); err == nil && h != nil {
				d.InUseBy = h.Name
			}
		}
	}
	d.Activity = a.Engine.Activity(app.ID)
	if withRun {
		run, err := a.Engine.LatestForApp(r.Context(), app.OrgID, app.ID)
		if err == nil {
			d.Run = run
		} else if !errors.Is(err, provisioning.ErrRunNotFound) {
			return d, err
		}
	}
	return d, nil
}

func (a *AppsAPI) areaNames(r *http.Request) (map[string]string, error) {
	list, err := a.Areas.List(r.Context(), orgOf(r))
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(list))
	for _, ar := range list {
		m[ar.ID] = ar.Name
	}
	return m, nil
}

func (a *AppsAPI) list(w http.ResponseWriter, r *http.Request) {
	list, err := a.Svc.Repo.List(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	names, err := a.areaNames(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]appDTO, 0, len(list))
	agents := map[string]string{}
	for _, app := range list {
		if !canManageArea(r, app.AreaID) {
			continue
		}
		d, err := a.dto(r, app, names, true)
		if err != nil {
			writeErr(w, err)
			return
		}
		d.Agent = a.agentOf(r, app.RecipeVersionID, agents)
		out = append(out, d)
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (a *AppsAPI) get(w http.ResponseWriter, r *http.Request) {
	app, err := a.Svc.Repo.Get(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	names, err := a.areaNames(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	d, err := a.dto(r, *app, names, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	d.Agent = a.agentOf(r, app.RecipeVersionID, map[string]string{})
	apierr.WriteJSON(w, http.StatusOK, d)
}

// keyAllowed diz se quem faz a requisição pode usar a chave de IA na área: o admin usa qualquer uma; o admin de área, só as
// ligadas à área dele (e sem chave, nada a conferir).
func (a *AppsAPI) keyAllowed(r *http.Request, keyID, areaID string) bool {
	if isOrgAdmin(r) || keyID == "" {
		return true
	}
	if a.KeyAreas == nil {
		return false
	}
	ok, err := a.KeyAreas.UsableInArea(r.Context(), keyID, areaID)
	return err == nil && ok
}

// agentOf devolve o agente de código da versão da Receita em que o app está (zoo-code quando a versão não diz); cache guarda o
// resultado por versão durante uma listagem.
func (a *AppsAPI) agentOf(r *http.Request, versionID string, cache map[string]string) string {
	if v, ok := cache[versionID]; ok {
		return v
	}
	agent := recipes.AgentZoo
	if a.Svc.Recipes != nil {
		if ver, err := a.Svc.Recipes.GetVersion(r.Context(), versionID); err == nil {
			if cfg, err := recipes.ParseEditorConfig(ver.EditorConfig); err == nil {
				agent = cfg.Agent
			}
		}
	}
	cache[versionID] = agent
	return agent
}

func (a *AppsAPI) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		AreaID   string `json:"areaId"`
		RecipeID string `json:"recipeId"`
		FolderID string `json:"folderId"`
		AIKeyID  string `json:"aiKeyId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !canManageArea(r, in.AreaID) {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	if !a.keyAllowed(r, in.AIKeyID, in.AreaID) {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	res, err := a.Svc.Create(r.Context(), orgOf(r), actorOf(r), apps.CreateInput{Name: in.Name, AreaID: in.AreaID, RecipeID: in.RecipeID, FolderID: in.FolderID, AIKeyID: in.AIKeyID})
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, map[string]string{"id": res.App.ID, "runId": res.RunID})
}

func (a *AppsAPI) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Svc.Repo.Get(r.Context(), orgOf(r), id); err != nil {
		writeErr(w, err)
		return
	}
	runID, err := a.Engine.Retry(r.Context(), orgOf(r), id)
	if errors.Is(err, provisioning.ErrRunNotFound) {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, map[string]string{"runId": runID})
}

func (a *AppsAPI) run(w http.ResponseWriter, r *http.Request) {
	v, err := a.Engine.Get(r.Context(), orgOf(r), r.PathValue("runId"))
	if errors.Is(err, provisioning.ErrRunNotFound) {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if !isOrgAdmin(r) {
		app, err := a.Svc.Repo.Get(r.Context(), orgOf(r), v.AppID)
		if err != nil || !canManageArea(r, app.AreaID) {
			apierr.Write(w, apierr.Forbidden())
			return
		}
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *AppsAPI) patch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TerminalEnabled        *bool   `json:"terminalEnabled"`
		PublicationMgmtEnabled *bool   `json:"publicationMgmtEnabled"`
		AIKeyID                *string `json:"aiKeyId"`
	}
	if !decode(w, r, &in) {
		return
	}
	app, err := a.Svc.Repo.Get(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	// terminal e gestão da publicação são liberações de segurança: só o admin da organização muda
	if !isOrgAdmin(r) && (in.TerminalEnabled != nil || in.PublicationMgmtEnabled != nil) {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	if in.AIKeyID != nil && !a.keyAllowed(r, *in.AIKeyID, app.AreaID) {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	if in.TerminalEnabled != nil {
		if err := a.Svc.Repo.SetTerminalEnabled(r.Context(), app.ID, *in.TerminalEnabled); err != nil {
			writeErr(w, err)
			return
		}
		if a.Svc.Audit != nil {
			_ = a.Svc.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "app.terminal", TargetType: "app", TargetID: app.ID, Details: map[string]any{"enabled": *in.TerminalEnabled}})
		}
	}
	if in.PublicationMgmtEnabled != nil {
		if err := a.Svc.Repo.SetPublicationMgmtEnabled(r.Context(), app.ID, *in.PublicationMgmtEnabled); err != nil {
			writeErr(w, err)
			return
		}
		if a.Svc.Audit != nil {
			_ = a.Svc.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "app.publication_mgmt", TargetType: "app", TargetID: app.ID, Details: map[string]any{"enabled": *in.PublicationMgmtEnabled}})
		}
	}
	if in.AIKeyID != nil {
		if err := a.Svc.SetAIKey(r.Context(), orgOf(r), actorOf(r), app.ID, *in.AIKeyID); err != nil {
			writeErr(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// Limites aceitos para a memória e o disco de um app (os mesmos dos padrões da instalação); 0 volta a seguir a Receita.
const (
	minAppMemoryMB = 256
	maxAppMemoryMB = 262144
	minAppDiskMB   = 100
	maxAppDiskMB   = 4194304
)

// resources define a memória e o disco só deste app. Vale na próxima vez que o ambiente liga: um ambiente ligado segue com os
// limites com que subiu, e a resposta avisa quando é preciso desligá-lo e ligá-lo de novo.
func (a *AppsAPI) resources(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MemoryMB int `json:"memoryMB"`
		DiskMB   int `json:"diskMB"`
	}
	if !decode(w, r, &in) {
		return
	}
	if (in.MemoryMB != 0 && (in.MemoryMB < minAppMemoryMB || in.MemoryMB > maxAppMemoryMB)) ||
		(in.DiskMB != 0 && (in.DiskMB < minAppDiskMB || in.DiskMB > maxAppDiskMB)) {
		apierr.Write(w, apierr.BadRequest(apierr.CodeAppResourcesInvalid, map[string]any{
			"minMemoryMB": minAppMemoryMB, "maxMemoryMB": maxAppMemoryMB, "minDiskMB": minAppDiskMB, "maxDiskMB": maxAppDiskMB}))
		return
	}
	app, err := a.Svc.Repo.Get(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	// um limite maior que a memória física do servidor nunca seria atingido e só esconderia o problema
	if in.MemoryMB > 0 {
		read := a.HostMemory
		if read == nil {
			read = metrics.ReadHostMemory
		}
		if total, _, err := read(); err == nil && total > 0 && uint64(in.MemoryMB) > total>>20 {
			apierr.Write(w, apierr.BadRequest(apierr.CodeAppResourcesExceedHost, map[string]any{"hostMB": total >> 20}))
			return
		}
	}
	if err := a.Svc.Repo.SetResources(r.Context(), app.ID, in.MemoryMB, in.DiskMB); err != nil {
		writeErr(w, err)
		return
	}
	if a.Svc.Audit != nil {
		_ = a.Svc.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "app.resources", TargetType: "app", TargetID: app.ID,
			Details: map[string]any{"memoryMB": in.MemoryMB, "diskMB": in.DiskMB, "previousMemoryMB": app.MemoryMB, "previousDiskMB": app.DiskMB}})
	}
	restart := false
	if ws, err := a.Svc.Repo.WorkspaceByApp(r.Context(), app.ID); err == nil {
		restart = ws.State == apps.StateRunning || ws.State == apps.StateStarting
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"memoryMB": in.MemoryMB, "diskMB": in.DiskMB, "restartNeeded": restart})
}

type appLogResponse struct {
	App    appDTO                   `json:"app"`
	Events []provisioning.EventView `json:"events"`
}

// log devolve o app com a execução mais recente e o registro detalhado dela (página de depuração).
func (a *AppsAPI) log(w http.ResponseWriter, r *http.Request) {
	app, err := a.Svc.Repo.Get(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	names, err := a.areaNames(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	d, err := a.dto(r, *app, names, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	events := []provisioning.EventView{}
	if d.Run != nil {
		if events, err = a.Engine.Events(r.Context(), d.Run.ID); err != nil {
			writeErr(w, err)
			return
		}
	}
	apierr.WriteJSON(w, http.StatusOK, appLogResponse{App: d, Events: events})
}
