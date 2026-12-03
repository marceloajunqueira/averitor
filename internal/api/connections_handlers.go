package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/settings"
)

// ConnectionsAPI expõe conexões e configurações da organização (admin).
type ConnectionsAPI struct {
	Conns    *connections.Service
	Settings *settings.Service
	Audit    *audit.Recorder
	// AfterConnectionCreated roda depois de cadastrar uma conexão (semeia a Receita padrão).
	AfterConnectionCreated func(ctx context.Context, orgID string)
}

// Mount registra as rotas.
func (a *ConnectionsAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/connections", g.Admin(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/connections", g.Admin(http.HandlerFunc(a.create)))
	mux.Handle("PATCH /api/v1/connections/{id}", g.Admin(http.HandlerFunc(a.update)))
	mux.Handle("DELETE /api/v1/connections/{id}", g.Admin(http.HandlerFunc(a.remove)))
	mux.Handle("POST /api/v1/connections/{id}/test", g.Admin(http.HandlerFunc(a.test)))
	mux.Handle("GET /api/v1/settings", g.Admin(http.HandlerFunc(a.getSettings)))
	mux.Handle("PUT /api/v1/settings", g.Admin(http.HandlerFunc(a.putSettings)))
}

type connBody struct {
	Kind        string          `json:"kind"`
	Provider    string          `json:"provider"`
	Name        string          `json:"name"`
	Config      json.RawMessage `json:"config"`
	Credentials string          `json:"credentials"`
}

func (b connBody) input() connections.Input {
	return connections.Input{Kind: b.Kind, Provider: b.Provider, Name: b.Name, Config: b.Config, Credentials: b.Credentials}
}

func (a *ConnectionsAPI) record(r *http.Request, action, id string, details map[string]any) {
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: action, TargetType: "connection", TargetID: id, Details: details})
	}
}

func (a *ConnectionsAPI) list(w http.ResponseWriter, r *http.Request) {
	list, err := a.Conns.List(r.Context(), orgOf(r), r.URL.Query().Get("kind"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (a *ConnectionsAPI) create(w http.ResponseWriter, r *http.Request) {
	var in connBody
	if !decode(w, r, &in) {
		return
	}
	c, err := a.Conns.Create(r.Context(), orgOf(r), in.input())
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "connection.create", c.ID, map[string]any{"kind": c.Kind, "provider": c.Provider, "name": c.Name})
	if a.AfterConnectionCreated != nil {
		a.AfterConnectionCreated(r.Context(), orgOf(r))
	}
	apierr.WriteJSON(w, http.StatusCreated, c)
}

func (a *ConnectionsAPI) update(w http.ResponseWriter, r *http.Request) {
	var in connBody
	if !decode(w, r, &in) {
		return
	}
	c, err := a.Conns.Update(r.Context(), orgOf(r), r.PathValue("id"), in.input())
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "connection.update", c.ID, map[string]any{"name": c.Name, "credentialsChanged": in.Credentials != ""})
	apierr.WriteJSON(w, http.StatusOK, c)
}

func (a *ConnectionsAPI) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if c, err := a.Conns.Get(r.Context(), orgOf(r), id); err == nil && c.Kind == connections.KindBackup {
		if st, err := a.Settings.Get(r.Context(), orgOf(r)); err == nil && st.BackupConnectionID == id && st.BackupStorage != settings.StorageLocal {
			apierr.Write(w, apierr.Conflict(apierr.CodeConnectionBackupInUse, nil))
			return
		}
		if pb, err := a.Settings.PublishedBackup(r.Context(), orgOf(r)); err == nil && pb.ConnectionID == id && pb.Storage != settings.StorageLocal {
			apierr.Write(w, apierr.Conflict(apierr.CodeConnectionBackupInUse, nil))
			return
		}
	}
	if err := a.Conns.Delete(r.Context(), orgOf(r), id); err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "connection.delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *ConnectionsAPI) test(w http.ResponseWriter, r *http.Request) {
	c, err := a.Conns.Test(r.Context(), orgOf(r), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, c)
}

func (a *ConnectionsAPI) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := a.Settings.Get(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *ConnectionsAPI) putSettings(w http.ResponseWriter, r *http.Request) {
	in := settings.Defaults() // campo ausente fica no padrão; 0 explícito vale onde é aceito (backup desligado)
	if !decode(w, r, &in) {
		return
	}
	if in.AppLoginConnectionID != "" {
		c, err := a.Conns.Get(r.Context(), orgOf(r), in.AppLoginConnectionID)
		if err != nil || c.Kind != connections.KindIdentity {
			apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsAppLoginInvalid, map[string]any{"field": "appLoginConnectionId"}))
			return
		}
	}
	if in.BackupStorage == "" || in.BackupStorage == settings.StorageLocal {
		in.BackupConnectionID = "" // só no servidor não há integração: um id antigo (já removido) não pode travar o salvamento
	}
	if in.BackupConnectionID != "" {
		c, err := a.Conns.Get(r.Context(), orgOf(r), in.BackupConnectionID)
		if err != nil || c.Kind != connections.KindBackup {
			apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, map[string]any{"field": "backupConnectionId"}))
			return
		}
	}
	prev, _ := a.Settings.Get(r.Context(), orgOf(r))
	v, err := a.Settings.Save(r.Context(), orgOf(r), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.Audit != nil && prev != nil && prev.AppLoginConnectionID != v.AppLoginConnectionID {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "settings.app_login", TargetType: "settings", Details: map[string]any{"connectionId": v.AppLoginConnectionID}})
	}
	if a.Audit != nil && prev != nil && prev.Language != v.Language {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: audit.ActionSettingsLanguage, TargetType: "settings", Details: map[string]any{"from": prev.Language, "to": v.Language}})
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "settings.update", TargetType: "settings"})
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}
