package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

// editorAction roda uma ação da barra do editor (a pessoa precisa estar com o bloqueio de edição do ambiente).
func editorAction[T any](run func(r *http.Request, u *users.User, id string) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.FromContext(r.Context())
		if !ok {
			apierr.Write(w, apierr.Unauthorized())
			return
		}
		res, err := run(r, u, r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		apierr.WriteJSON(w, http.StatusOK, res)
	}
}

func (a *WorkspacesAPI) changes(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.Changes(r.Context(), u, id)
	})(w, r)
}

func (a *WorkspacesAPI) save(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.Save(r.Context(), u, id)
	})(w, r)
}

// preview: com start, inicia o app da prévia (POST); sem start, só sonda (GET, nunca altera estado).
func (a *WorkspacesAPI) preview(start bool) http.HandlerFunc {
	return editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.Preview(r.Context(), u, id, start)
	})
}

func (a *WorkspacesAPI) restartPreview(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.RestartPreview(r.Context(), u, id)
	})(w, r)
}

func (a *WorkspacesAPI) localEnv(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.LocalEnv(r.Context(), u, id)
	})(w, r)
}

func (a *WorkspacesAPI) saveLocalEnv(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Vars []workspaces.LocalVar `json:"vars"`
	}
	if !decode(w, r, &in) {
		return
	}
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.SaveLocalEnv(r.Context(), u, id, in.Vars)
	})(w, r)
}

func (a *WorkspacesAPI) publication(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.PublicationState(r.Context(), u, id)
	})(w, r)
}
