package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/settings"
)

// InstanceBackupAPI expõe o backup do próprio Averitor. No standalone (MountTenant) ele segue as configurações dos apps e é do admin
// da instalação; no multi-tenant (MountCentral) tem configuração e integrações próprias e é só dos super admins.
type InstanceBackupAPI struct {
	Svc *instancebackup.Service
	// Audit do tenant (standalone).
	Audit *audit.Recorder

	// Só na central:
	PlatformSettings *instancebackup.PlatformStore
	Conns            *connections.Service // conexões de backup da plataforma (platform.db)
	CentralAudit     *platform.Audit
	Google           *GoogleDriveAPI
}

// MountTenant registra as rotas do standalone (o multi-tenant não as monta: o admin de um tenant nunca vê o backup da plataforma).
func (a *InstanceBackupAPI) MountTenant(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/instance-backups", g.Admin(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/instance-backups", g.Admin(http.HandlerFunc(a.runTenant)))
	mux.Handle("POST /api/v1/instance-backups/retention", g.Admin(http.HandlerFunc(a.retentionTenant)))
}

func (a *InstanceBackupAPI) list(w http.ResponseWriter, r *http.Request) {
	l, err := a.Svc.List(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, l)
}

func (a *InstanceBackupAPI) start(w http.ResponseWriter) bool {
	if err := a.Svc.StartNow(); err != nil {
		if errors.Is(err, instancebackup.ErrBusy) {
			apierr.Write(w, apierr.Conflict("instance_backup.busy", nil))
			return false
		}
		writeErr(w, err)
		return false
	}
	return true
}

func (a *InstanceBackupAPI) runTenant(w http.ResponseWriter, r *http.Request) {
	if !a.start(w) {
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "instance_backup.create", TargetType: "instance"})
	}
	w.WriteHeader(http.StatusAccepted)
}

// MountCentral registra as rotas da central; guard é o guarda CentralAuth.
func (a *InstanceBackupAPI) MountCentral(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	h := func(f http.HandlerFunc) http.Handler { return guard(f) }
	mux.Handle("GET /api/v1/central/backup", h(a.centralGet))
	mux.Handle("PUT /api/v1/central/backup/settings", h(a.centralPut))
	mux.Handle("PUT /api/v1/central/backup/default", h(a.centralPutDefault))
	mux.Handle("POST /api/v1/central/backup/run", h(a.centralRun))
	mux.Handle("POST /api/v1/central/backup/retention", h(a.centralRetention))
	mux.Handle("GET /api/v1/central/backup/connections", h(a.connList))
	mux.Handle("POST /api/v1/central/backup/connections", h(a.connCreate))
	mux.Handle("PATCH /api/v1/central/backup/connections/{id}", h(a.connUpdate))
	mux.Handle("DELETE /api/v1/central/backup/connections/{id}", h(a.connDelete))
	mux.Handle("POST /api/v1/central/backup/connections/{id}/test", h(a.connTest))
	if a.Google != nil {
		a.Google.MountWith(mux, guard, "/api/v1/central/backup/connections/{id}/google/authorize", "/api/v1/central/backup/google-callback")
	}
}

func (a *InstanceBackupAPI) record(r *http.Request, action, target string, details map[string]any) {
	if a.CentralAudit == nil {
		return
	}
	actor := ""
	if adm, ok := CentralAdmin(r.Context()); ok {
		actor = adm.Email
	}
	_ = a.CentralAudit.Record(r.Context(), platform.AuditEvent{Actor: actor, Action: action, TargetType: "central", TargetID: target, Details: details})
}

type centralBackupView struct {
	Settings instancebackup.PlatformSettings `json:"settings"`
	// Default é o Averitor Padrão: a integração que recebe o backup de quem escolhe o Padrão (vazio = pasta do servidor).
	Default instancebackup.DefaultSettings `json:"default"`
	Listing *instancebackup.Listing        `json:"listing"`
}

func (a *InstanceBackupAPI) centralGet(w http.ResponseWriter, r *http.Request) {
	st, err := a.PlatformSettings.Get(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	def, err := a.PlatformSettings.GetDefault(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	l, err := a.Svc.List(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, centralBackupView{Settings: st, Default: def, Listing: l})
}

func (a *InstanceBackupAPI) centralPut(w http.ResponseWriter, r *http.Request) {
	in := instancebackup.PlatformDefaults() // campo ausente fica no padrão; 0 explícito desliga
	if !decode(w, r, &in) {
		return
	}
	if in.BackupConnectionID != "" {
		c, err := a.Conns.Get(r.Context(), instancebackup.PlatformOrg, in.BackupConnectionID)
		if err != nil || c.Kind != connections.KindBackup {
			apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, map[string]any{"field": "backupConnectionId"}))
			return
		}
	}
	saved, err := a.PlatformSettings.Save(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "instance_backup.settings", "backup", map[string]any{"storage": saved.BackupStorage, "retentionDays": saved.BackupRetentionDays, "hour": saved.BackupHour})
	apierr.WriteJSON(w, http.StatusOK, saved)
}

// centralPutDefault escolhe onde vai o Averitor Padrão: a pasta do servidor (connectionId vazio) ou uma integração de backup da central.
func (a *InstanceBackupAPI) centralPutDefault(w http.ResponseWriter, r *http.Request) {
	var in instancebackup.DefaultSettings
	if !decode(w, r, &in) {
		return
	}
	if in.ConnectionID != "" {
		c, err := a.Conns.Get(r.Context(), instancebackup.PlatformOrg, in.ConnectionID)
		if err != nil || c.Kind != connections.KindBackup {
			apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, map[string]any{"field": "connectionId"}))
			return
		}
	}
	if err := a.PlatformSettings.SaveDefault(r.Context(), in); err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "instance_backup.default", "backup", map[string]any{"connectionId": in.ConnectionID})
	apierr.WriteJSON(w, http.StatusOK, in)
}

func (a *InstanceBackupAPI) centralRun(w http.ResponseWriter, r *http.Request) {
	if !a.start(w) {
		return
	}
	a.record(r, "instance_backup.create", "backup", nil)
	w.WriteHeader(http.StatusAccepted)
}

func (a *InstanceBackupAPI) connList(w http.ResponseWriter, r *http.Request) {
	list, err := a.Conns.List(r.Context(), instancebackup.PlatformOrg, connections.KindBackup)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (a *InstanceBackupAPI) connCreate(w http.ResponseWriter, r *http.Request) {
	var in connBody
	if !decode(w, r, &in) {
		return
	}
	in.Kind = connections.KindBackup
	c, err := a.Conns.Create(r.Context(), instancebackup.PlatformOrg, in.input())
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "instance_backup.connection_create", c.ID, map[string]any{"provider": c.Provider, "name": c.Name})
	apierr.WriteJSON(w, http.StatusCreated, c)
}

func (a *InstanceBackupAPI) connUpdate(w http.ResponseWriter, r *http.Request) {
	var in connBody
	if !decode(w, r, &in) {
		return
	}
	c, err := a.Conns.Update(r.Context(), instancebackup.PlatformOrg, r.PathValue("id"), in.input())
	if err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "instance_backup.connection_update", c.ID, map[string]any{"name": c.Name, "credentialsChanged": in.Credentials != ""})
	apierr.WriteJSON(w, http.StatusOK, c)
}

func (a *InstanceBackupAPI) inUse(ctx context.Context, id string) bool {
	st, err := a.PlatformSettings.Get(ctx)
	if err == nil && st.BackupConnectionID == id && st.BackupStorage != settings.StorageLocal {
		return true
	}
	def, err := a.PlatformSettings.GetDefault(ctx)
	return err == nil && def.ConnectionID == id
}

func (a *InstanceBackupAPI) connDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if a.inUse(r.Context(), id) {
		apierr.Write(w, apierr.Conflict(apierr.CodeConnectionBackupInUse, nil))
		return
	}
	if err := a.Conns.Delete(r.Context(), instancebackup.PlatformOrg, id); err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "instance_backup.connection_delete", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *InstanceBackupAPI) connTest(w http.ResponseWriter, r *http.Request) {
	c, err := a.Conns.Test(r.Context(), instancebackup.PlatformOrg, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, c)
}

func (a *InstanceBackupAPI) startRetention(w http.ResponseWriter) bool {
	if err := a.Svc.StartRetention(); err != nil {
		if errors.Is(err, instancebackup.ErrBusy) {
			apierr.Write(w, apierr.Conflict("instance_backup.busy", nil))
			return false
		}
		writeErr(w, err)
		return false
	}
	return true
}

// retentionTenant e centralRetention apagam agora os backups do Averitor que passaram do prazo (sem criar backup novo).
func (a *InstanceBackupAPI) retentionTenant(w http.ResponseWriter, r *http.Request) {
	if !a.startRetention(w) {
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "instance_backup.apply_retention", TargetType: "instance"})
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *InstanceBackupAPI) centralRetention(w http.ResponseWriter, r *http.Request) {
	if !a.startRetention(w) {
		return
	}
	a.record(r, "instance_backup.apply_retention", "backup", nil)
	w.WriteHeader(http.StatusAccepted)
}
