package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/settings"
)

// PublishedBackupsAPI expõe o backup e a restauração dos apps publicados e o limite de volumes (spec 007, contracts/api.md). Tudo é só de
// administrador: o backup contém variáveis secretas. No multi-tenant os limites só se alteram na central.
type PublishedBackupsAPI struct {
	Svc      *pubbackup.Service
	Settings *settings.Service
	// Conns confere se a integração escolhida é de backup (opcional).
	Conns *connections.Service
	Areas *areas.Repo
	Audit *audit.Recorder
	// Multi é verdadeiro no modo multi-tenant: o admin do tenant só lê os limites.
	Multi bool
}

// CodeVolumeLimitCentralOnly é o erro de quem tenta alterar o limite onde só a central pode.
const CodeVolumeLimitCentralOnly = "volume_limit.central_only"

// Mount registra as rotas.
func (a *PublishedBackupsAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/published-backups", g.Admin(http.HandlerFunc(a.overview)))
	mux.Handle("POST /api/v1/published-backups", g.Admin(http.HandlerFunc(a.createAll)))
	mux.Handle("POST /api/v1/published-backups/retention", g.Admin(http.HandlerFunc(a.applyRetention)))
	mux.Handle("GET /api/v1/apps/{id}/published-backups", g.Admin(http.HandlerFunc(a.get)))
	mux.Handle("POST /api/v1/apps/{id}/published-backups", g.Admin(http.HandlerFunc(a.create)))
	mux.Handle("PUT /api/v1/apps/{id}/published-backups/settings", g.Admin(http.HandlerFunc(a.putSettings)))
	mux.Handle("POST /api/v1/apps/{id}/published-backups/{name}/restore", g.Admin(http.HandlerFunc(a.restore)))
	mux.Handle("DELETE /api/v1/apps/{id}/published-backups/{name}", g.Admin(http.HandlerFunc(a.remove)))
	mux.Handle("GET /api/v1/apps/{id}/published-backups/{name}/download", g.Admin(http.HandlerFunc(a.download)))
	mux.Handle("GET /api/v1/published-backups/config", g.Admin(http.HandlerFunc(a.getConfig)))
	mux.Handle("PUT /api/v1/published-backups/config", g.Admin(http.HandlerFunc(a.putConfig)))
	mux.Handle("GET /api/v1/volume-limits", g.Admin(http.HandlerFunc(a.getLimits)))
	mux.Handle("PUT /api/v1/volume-limits", g.Admin(http.HandlerFunc(a.putLimits)))
	mux.Handle("PUT /api/v1/apps/{id}/volume-limit", g.Admin(http.HandlerFunc(a.putAppLimit)))
}

func (a *PublishedBackupsAPI) audit(r *http.Request, action, targetType, targetID string, details map[string]any) {
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: action, TargetType: targetType, TargetID: targetID, Details: details})
	}
}

type publishedOverviewApp struct {
	pubbackup.OverviewApp
	AreaName string `json:"areaName"`
}

type publishedOverview struct {
	Storage     string                 `json:"storage"`
	Destination string                 `json:"destination"`
	Contact     string                 `json:"contact"`
	Apps        []publishedOverviewApp `json:"apps"`
}

func (a *PublishedBackupsAPI) overview(w http.ResponseWriter, r *http.Request) {
	ov, err := a.Svc.Overview(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	names := map[string]string{}
	if a.Areas != nil {
		if list, err := a.Areas.List(r.Context(), orgOf(r)); err == nil {
			for _, ar := range list {
				names[ar.ID] = ar.Name
			}
		}
	}
	out := publishedOverview{Storage: ov.Storage, Destination: ov.Destination, Contact: ov.Contact, Apps: make([]publishedOverviewApp, 0, len(ov.Apps))}
	for _, app := range ov.Apps {
		out.Apps = append(out.Apps, publishedOverviewApp{OverviewApp: app, AreaName: names[app.AreaID]})
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

type publishedAppResponse struct {
	AppID          string           `json:"appId"`
	Enabled        bool             `json:"enabled"`
	Coverage       string           `json:"coverage"`
	CoverageReason string           `json:"coverageReason"`
	LastOKAt       string           `json:"lastOkAt"`
	LastError      string           `json:"lastError"`
	LastErrorAt    string           `json:"lastErrorAt"`
	VolumesBytes   *int64           `json:"volumesBytes"`
	MeasuredAt     string           `json:"measuredAt"`
	LimitBytes     int64            `json:"limitBytes"`
	LimitSource    string           `json:"limitSource"`
	OverLimit      bool             `json:"overLimit"`
	Busy           string           `json:"busy"`
	Step           string           `json:"step"`
	Done           int64            `json:"done"`
	Total          int64            `json:"total"`
	Destination    string           `json:"destination"`
	Storage        string           `json:"storage"`
	Backups        []pubbackup.Info `json:"backups"`
	Runs           []pubbackup.Run  `json:"runs"`
}

func (a *PublishedBackupsAPI) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	l, err := a.Svc.List(r.Context(), orgOf(r), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := publishedAppResponse{
		AppID: id, Enabled: l.Settings.Enabled, Coverage: l.State.Coverage, CoverageReason: l.State.CoverageReason, LastOKAt: l.State.LastOKAt,
		LastError: l.State.LastError, LastErrorAt: l.State.LastErrorAt, VolumesBytes: l.State.VolumesBytes, MeasuredAt: l.State.MeasuredAt,
		LimitBytes: l.Limit.Bytes, LimitSource: l.Limit.Source, Busy: l.Busy, Destination: l.Destination, Storage: l.Storage, Backups: l.Backups, Runs: l.Runs,
	}
	out.Step, out.Done, out.Total = a.Svc.Step(id)
	if l.State.VolumesBytes != nil {
		out.OverLimit = *l.State.VolumesBytes > l.Limit.Bytes
	}
	if !out.Enabled {
		out.Coverage, out.CoverageReason = pubbackup.CoverageNone, pubbackup.ReasonDisabled
	}
	out.Coverage, out.CoverageReason = a.Svc.DisplayCoverage(out.Coverage, out.CoverageReason, out.LastOKAt)
	if managed, err := a.Svc.Repo.IsManaged(r.Context(), id); err == nil && !managed {
		out.Coverage, out.CoverageReason, out.Enabled = pubbackup.CoverageUnmanaged, "", false
	}
	if out.Backups == nil {
		out.Backups = []pubbackup.Info{}
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

// createAll começa o backup de todos os apps publicados e volta na hora com quantos entraram na fila.
func (a *PublishedBackupsAPI) createAll(w http.ResponseWriter, r *http.Request) {
	res, err := a.Svc.StartBackupAll(r.Context(), orgOf(r), actorOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, res)
}

// create só começa o trabalho (pode levar minutos): a tela acompanha pela listagem.
func (a *PublishedBackupsAPI) create(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.StartBackup(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *PublishedBackupsAPI) putSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return
	}
	id := r.PathValue("id")
	if _, err := a.Svc.Apps.Get(r.Context(), orgOf(r), id); err != nil {
		writeErr(w, pubbackup.ErrNotFound)
		return
	}
	if err := a.Svc.Repo.SetEnabled(r.Context(), id, *in.Enabled); err != nil {
		writeErr(w, err)
		return
	}
	_ = a.Svc.RefreshCoverage(r.Context(), orgOf(r), id)
	a.audit(r, "published_backup.toggle", "app", id, map[string]any{"enabled": *in.Enabled})
	w.WriteHeader(http.StatusNoContent)
}

func (a *PublishedBackupsAPI) restore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
		DryRun  bool `json:"dryRun"`
	}
	if !decode(w, r, &in) {
		return
	}
	id, name := r.PathValue("id"), r.PathValue("name")
	if in.DryRun {
		plan, err := a.Svc.Plan(r.Context(), orgOf(r), id, name)
		if err != nil {
			writeErr(w, err)
			return
		}
		apierr.WriteJSON(w, http.StatusOK, plan)
		return
	}
	if err := a.Svc.StartRestore(r.Context(), orgOf(r), actorOf(r), id, name, in.Confirm); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *PublishedBackupsAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.Delete(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// download entrega o arquivo cifrado que está no servidor; sem a chave do tenant ele não abre.
func (a *PublishedBackupsAPI) download(w http.ResponseWriter, r *http.Request) {
	rc, size, err := a.Svc.Open(r.Context(), orgOf(r), r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		writeErr(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(size))
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("name")+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

// ---------- configuração (retenção, hora e destino) ----------

func (a *PublishedBackupsAPI) getConfig(w http.ResponseWriter, r *http.Request) {
	pb, err := a.Settings.PublishedBackup(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, pb)
}

func (a *PublishedBackupsAPI) putConfig(w http.ResponseWriter, r *http.Request) {
	var in settings.PublishedBackup
	if !decode(w, r, &in) {
		return
	}
	if in.ConnectionID != "" && a.Conns != nil {
		c, err := a.Conns.Get(r.Context(), orgOf(r), in.ConnectionID)
		if err != nil || c.Kind != connections.KindBackup {
			apierr.Write(w, apierr.BadRequest(apierr.CodeSettingsInvalid, map[string]any{"field": "connectionId"}))
			return
		}
	}
	prev, _ := a.Settings.PublishedBackup(r.Context(), orgOf(r))
	saved, err := a.Settings.SavePublishedBackup(r.Context(), orgOf(r), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.audit(r, "published_backup.config", "settings", "published_backup", map[string]any{
		"retentionDays": map[string]any{"from": prev.RetentionDays, "to": saved.RetentionDays},
		"hour":          map[string]any{"from": prev.Hour, "to": saved.Hour},
		"storage":       map[string]any{"from": prev.Storage, "to": saved.Storage},
	})
	apierr.WriteJSON(w, http.StatusOK, saved)
}

// ---------- limites ----------

type volumeLimitsView struct {
	DefaultBytes   int64  `json:"defaultBytes"`
	TenantBytes    *int64 `json:"tenantBytes"`
	EffectiveBytes int64  `json:"effectiveBytes"`
	Contact        string `json:"contact"`
	// Editable diz se este perfil altera os limites aqui (standalone) ou só os vê (o tenant, onde quem altera é a central).
	Editable bool `json:"editable"`
}

func (a *PublishedBackupsAPI) getLimits(w http.ResponseWriter, r *http.Request) {
	src := a.Svc.Limiter.Source
	def, contact, err := src.Defaults(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	tenant, err := src.TenantLimit(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := volumeLimitsView{DefaultBytes: def, TenantBytes: tenant, EffectiveBytes: def, Contact: contact, Editable: !a.Multi}
	if tenant != nil {
		out.EffectiveBytes = *tenant
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func centralOnly(w http.ResponseWriter) {
	apierr.Write(w, apierr.New(http.StatusForbidden, CodeVolumeLimitCentralOnly, nil))
}

func (a *PublishedBackupsAPI) putLimits(w http.ResponseWriter, r *http.Request) {
	if a.Multi {
		centralOnly(w)
		return
	}
	var in struct {
		DefaultBytes int64  `json:"defaultBytes"`
		Contact      string `json:"contact"`
	}
	if !decode(w, r, &in) {
		return
	}
	old, _ := a.Settings.VolumeLimits(r.Context(), orgOf(r))
	saved, err := a.Settings.SaveVolumeLimits(r.Context(), orgOf(r), settings.VolumeLimits{DefaultBytes: in.DefaultBytes, Contact: in.Contact})
	if err != nil {
		writeVolumeLimitErr(w, err)
		return
	}
	a.audit(r, "volume_limit.set", "settings", "volume_limit", map[string]any{"scope": "default", "from": old.DefaultBytes, "to": saved.DefaultBytes})
	apierr.WriteJSON(w, http.StatusOK, volumeLimitsView{DefaultBytes: saved.DefaultBytes, EffectiveBytes: saved.DefaultBytes, Contact: saved.Contact, Editable: true})
}

func (a *PublishedBackupsAPI) putAppLimit(w http.ResponseWriter, r *http.Request) {
	if a.Multi {
		centralOnly(w)
		return
	}
	var in struct {
		LimitBytes *int64 `json:"limitBytes"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if _, err := a.Svc.Apps.Get(r.Context(), orgOf(r), id); err != nil {
		writeErr(w, pubbackup.ErrNotFound)
		return
	}
	if in.LimitBytes != nil {
		if err := settings.ValidVolumeLimit(*in.LimitBytes); err != nil {
			writeVolumeLimitErr(w, err)
			return
		}
	}
	old, _ := a.Svc.Repo.Settings(r.Context(), id)
	if err := a.Svc.Repo.SetLimit(r.Context(), id, in.LimitBytes); err != nil {
		writeErr(w, err)
		return
	}
	a.audit(r, "volume_limit.set", "app", id, map[string]any{"scope": "app", "from": old.LimitBytes, "to": in.LimitBytes})
	w.WriteHeader(http.StatusNoContent)
}

// writeVolumeLimitErr responde 400 volume_limit.invalid para valor fora da faixa ou contato grande demais.
func writeVolumeLimitErr(w http.ResponseWriter, err error) {
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		apierr.Write(w, apierr.BadRequest("volume_limit.invalid", map[string]any{"field": fe.Field}))
		return
	}
	writeErr(w, err)
}

// applyRetention apaga agora o que passou do prazo configurado (sem criar backups) e volta na hora; a poda corre em segundo plano.
func (a *PublishedBackupsAPI) applyRetention(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.StartRetention(orgOf(r)); err != nil {
		writeErr(w, err)
		return
	}
	a.audit(r, "published_backup.apply_retention", "settings", "published-backups", nil)
	w.WriteHeader(http.StatusAccepted)
}
