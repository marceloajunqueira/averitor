package api

import (
	"net/http"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/users"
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

func (a *WorkspacesAPI) publication(w http.ResponseWriter, r *http.Request) {
	editorAction(func(r *http.Request, u *users.User, id string) (any, error) {
		return a.Svc.PublicationState(r.Context(), u, id)
	})(w, r)
}
