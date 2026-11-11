package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/workspaces"
)

// WorkspacesAPI expõe a tela do user (listar e abrir) e as ações de bloqueio e de liga/desliga do admin.
type WorkspacesAPI struct {
	Svc *workspaces.Service
}

// Mount registra as rotas.
func (a *WorkspacesAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/my/apps", g.Auth(http.HandlerFunc(a.myApps)))
	mux.Handle("POST /api/v1/my/apps/{id}/open", g.Auth(http.HandlerFunc(a.open)))
	mux.Handle("GET /api/v1/my/apps/{id}/status", g.Auth(http.HandlerFunc(a.status)))
	mux.Handle("GET /api/v1/my/apps/{id}/usage", g.Auth(http.HandlerFunc(a.usage)))
	mux.Handle("POST /api/v1/my/apps/{id}/terminal", g.Auth(http.HandlerFunc(a.terminal)))
	mux.Handle("GET /api/v1/my/apps/{id}/changes", g.Auth(http.HandlerFunc(a.changes)))
	mux.Handle("POST /api/v1/my/apps/{id}/save", g.Auth(http.HandlerFunc(a.save)))
	mux.Handle("POST /api/v1/my/apps/{id}/preview", g.Auth(http.HandlerFunc(a.preview(true))))
	mux.Handle("POST /api/v1/my/apps/{id}/preview/restart", g.Auth(http.HandlerFunc(a.restartPreview)))
	mux.Handle("GET /api/v1/my/apps/{id}/preview", g.Auth(http.HandlerFunc(a.preview(false))))
	mux.Handle("GET /api/v1/my/apps/{id}/publication", g.Auth(http.HandlerFunc(a.publication)))
	mux.Handle("GET /api/v1/my/apps/{id}/local-env", g.Auth(http.HandlerFunc(a.localEnv)))
	mux.Handle("PUT /api/v1/my/apps/{id}/local-env", g.Auth(http.HandlerFunc(a.saveLocalEnv)))
	mux.Handle("POST /api/v1/apps/{id}/workspace/lock/release", g.AppManager(http.HandlerFunc(a.releaseLock)))
	mux.Handle("POST /api/v1/apps/{id}/workspace/stop", g.AppManager(http.HandlerFunc(a.stop)))
	mux.Handle("POST /api/v1/apps/{id}/workspace/start", g.AppManager(http.HandlerFunc(a.start)))
	// recria, vazio, o ambiente que ficou num servidor perdido (sem nomes de servidor: o tenant só vê o ambiente)
	mux.Handle("POST /api/v1/apps/{id}/recreate", g.AppManager(http.HandlerFunc(a.recreate)))
}

func (a *WorkspacesAPI) myApps(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	list, err := a.Svc.MyApps(r.Context(), u)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (a *WorkspacesAPI) open(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	res, err := a.Svc.Open(r.Context(), u, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (a *WorkspacesAPI) status(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	res, err := a.Svc.Status(r.Context(), u, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (a *WorkspacesAPI) usage(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	res, err := a.Svc.Usage(r.Context(), u, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (a *WorkspacesAPI) releaseLock(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.ReleaseLock(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *WorkspacesAPI) stop(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.RequestStop(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), "manual"); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *WorkspacesAPI) recreate(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.Recreate(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *WorkspacesAPI) start(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	if err := a.Svc.Resume(r.Context(), u, r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *WorkspacesAPI) terminal(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	res, err := a.Svc.OpenTerminal(r.Context(), u, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}
