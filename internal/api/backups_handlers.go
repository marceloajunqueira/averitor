package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/backups"
)

// BackupsAPI expõe os backups da pasta de dados dos apps (admin).
type BackupsAPI struct {
	Svc *backups.Service
}

// Mount registra as rotas.
func (a *BackupsAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/backups", g.Admin(http.HandlerFunc(a.overview)))
	mux.Handle("POST /api/v1/backups", g.Admin(http.HandlerFunc(a.createAll)))
	mux.Handle("POST /api/v1/backups/retention", g.Admin(http.HandlerFunc(a.applyRetention)))
	mux.Handle("POST /api/v1/backups/migrate-layout", g.Admin(http.HandlerFunc(a.migrateLayout)))
	mux.Handle("GET /api/v1/apps/{id}/backups", g.AppManager(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/apps/{id}/backups", g.AppManager(http.HandlerFunc(a.create)))
	mux.Handle("POST /api/v1/apps/{id}/backups/{name}/restore", g.AppManager(http.HandlerFunc(a.restore)))
	mux.Handle("DELETE /api/v1/apps/{id}/backups/{name}", g.AppManager(http.HandlerFunc(a.remove)))
}

// createAll começa o backup de todos os apps (um de cada vez) e volta na hora com quantos entraram na fila.
func (a *BackupsAPI) createAll(w http.ResponseWriter, r *http.Request) {
	res, err := a.Svc.StartBackupAll(r.Context(), orgOf(r), actorOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, res)
}

func (a *BackupsAPI) overview(w http.ResponseWriter, r *http.Request) {
	o, err := a.Svc.Overview(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, o)
}

func (a *BackupsAPI) list(w http.ResponseWriter, r *http.Request) {
	l, err := a.Svc.List(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, l)
}

// create e restore só começam o trabalho (pode levar minutos): a tela acompanha pela listagem.
func (a *BackupsAPI) create(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.StartBackup(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *BackupsAPI) restore(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.StartRestore(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *BackupsAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.Delete(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// migrateLayout leva os backups antigos dos ambientes ao layout novo (workspaces/) nos destinos externos e devolve a situação de cada um.
// Idempotente e retomável; enquanto não termina, os backups antigos continuam listados e restauráveis (spec 007, FR-027).
func (a *BackupsAPI) migrateLayout(w http.ResponseWriter, r *http.Request) {
	res, err := a.Svc.MigrateLayout(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.Svc.Audit != nil {
		_ = a.Svc.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "backup.migrate_layout", TargetType: "settings", TargetID: "backups", Details: map[string]any{"destinations": len(res)}})
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"destinations": res})
}

// applyRetention apaga agora o que passou do prazo configurado (sem criar backups) e volta na hora; a poda corre em segundo plano.
func (a *BackupsAPI) applyRetention(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.StartRetention(orgOf(r)); err != nil {
		writeErr(w, err)
		return
	}
	if a.Svc.Audit != nil {
		_ = a.Svc.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "backup.apply_retention", TargetType: "settings", TargetID: "backups"})
	}
	w.WriteHeader(http.StatusAccepted)
}
