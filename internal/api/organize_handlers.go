package api

import (
	"net/http"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/areas"
)

// OrganizeAPI expõe pastas, mover e excluir apps e áreas (admin).
type OrganizeAPI struct {
	Areas   *areas.Service
	Mover   *apps.Mover
	Deleter *apps.Deleter
}

type folderDTO struct {
	ID     string `json:"id"`
	AreaID string `json:"areaId"`
	Name   string `json:"name"`
}

// Mount registra as rotas.
func (a *OrganizeAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/folders", g.Admin(http.HandlerFunc(a.listFolders)))
	mux.Handle("POST /api/v1/folders", g.Admin(http.HandlerFunc(a.createFolder)))
	mux.Handle("PATCH /api/v1/folders/{id}", g.Admin(http.HandlerFunc(a.renameFolder)))
	mux.Handle("DELETE /api/v1/folders/{id}", g.Admin(http.HandlerFunc(a.deleteFolder)))
	mux.Handle("PATCH /api/v1/areas/{id}", g.Admin(http.HandlerFunc(a.renameArea)))
	mux.Handle("DELETE /api/v1/areas/{id}", g.Admin(http.HandlerFunc(a.deleteArea)))
	mux.Handle("POST /api/v1/apps/{id}/move", g.Admin(http.HandlerFunc(a.move)))
	mux.Handle("DELETE /api/v1/apps/{id}", g.Admin(http.HandlerFunc(a.deleteApp)))
}

func (a *OrganizeAPI) listFolders(w http.ResponseWriter, r *http.Request) {
	list, err := a.Areas.Repo.Folders(r.Context(), orgOf(r), r.URL.Query().Get("areaId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]folderDTO, 0, len(list))
	for _, f := range list {
		out = append(out, folderDTO{ID: f.ID, AreaID: f.AreaID, Name: f.Name})
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (a *OrganizeAPI) createFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AreaID string `json:"areaId"`
		Name   string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	f, err := a.Areas.Repo.CreateFolder(r.Context(), orgOf(r), in.AreaID, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, folderDTO{ID: f.ID, AreaID: f.AreaID, Name: f.Name})
}

func (a *OrganizeAPI) renameFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Areas.Repo.RenameFolder(r.Context(), orgOf(r), r.PathValue("id"), in.Name); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *OrganizeAPI) deleteFolder(w http.ResponseWriter, r *http.Request) {
	if err := a.Areas.Repo.DeleteFolder(r.Context(), orgOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *OrganizeAPI) renameArea(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Areas.Rename(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.Name); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *OrganizeAPI) deleteArea(w http.ResponseWriter, r *http.Request) {
	if err := a.Areas.Delete(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *OrganizeAPI) move(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AreaID   string `json:"areaId"`
		FolderID string `json:"folderId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Mover.Move(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.AreaID, in.FolderID); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *OrganizeAPI) deleteApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		KeepRepo        bool `json:"keepRepo"`
		KeepPublication bool `json:"keepPublication"`
		Confirm         bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	opt := apps.DeleteOptions{KeepRepo: in.KeepRepo, KeepPublication: in.KeepPublication, Confirm: in.Confirm}
	if a.Deleter.Queue != nil {
		if err := a.Deleter.Enqueue(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), opt); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if err := a.Deleter.Delete(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), opt); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
