package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
)

// AIKeysAPI expõe o cadastro de chaves de IA (admin; o admin de área só lista as chaves ligadas às áreas dele). O segredo é só de escrita.
type AIKeysAPI struct {
	Svc   *aikeys.Service
	Audit *audit.Recorder
}

// Mount registra as rotas.
func (a *AIKeysAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/ai-keys", g.Manager(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/ai-keys", g.Admin(http.HandlerFunc(a.create)))
	mux.Handle("PATCH /api/v1/ai-keys/{id}", g.Admin(http.HandlerFunc(a.update)))
	mux.Handle("DELETE /api/v1/ai-keys/{id}", g.Admin(http.HandlerFunc(a.remove)))
}

func (a *AIKeysAPI) record(r *http.Request, action, id string, details map[string]any) {
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: action, TargetType: "ai_key", TargetID: id, Details: details})
	}
}

func (a *AIKeysAPI) list(w http.ResponseWriter, r *http.Request) {
	list, err := a.Svc.List(r.Context(), orgOf(r))
	if !isOrgAdmin(r) && err == nil {
		ids, _ := managedAreaIDs(r)
		list, err = a.Svc.ListForAreas(r.Context(), orgOf(r), ids)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (a *AIKeysAPI) create(w http.ResponseWriter, r *http.Request) {
	var in aikeys.Input
	if !decode(w, r, &in) {
		return
	}
	k, err := a.Svc.Create(r.Context(), orgOf(r), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "ai_key.create", k.ID, map[string]any{"name": k.Name, "model": k.Model, "areas": k.AreaIDs})
	apierr.WriteJSON(w, http.StatusCreated, k)
}

func (a *AIKeysAPI) update(w http.ResponseWriter, r *http.Request) {
	var in aikeys.Input
	if !decode(w, r, &in) {
		return
	}
	k, err := a.Svc.Update(r.Context(), orgOf(r), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "ai_key.update", k.ID, map[string]any{"name": k.Name, "model": k.Model, "secretChanged": in.APIKey != "", "areas": k.AreaIDs})
	apierr.WriteJSON(w, http.StatusOK, k)
}

func (a *AIKeysAPI) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.Svc.Delete(r.Context(), orgOf(r), id); err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "ai_key.delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
}
