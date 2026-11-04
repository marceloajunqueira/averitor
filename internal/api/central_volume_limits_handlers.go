package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/settings"
)

// CentralVolumeLimits são as rotas da central para o limite de tamanho dos volumes dos apps publicados (spec 007, FR-022 e FR-023): o padrão
// global, a exceção por tenant e a exceção por app (gravada no banco do tenant). Só o super admin altera; o admin de tenant só lê.
type CentralVolumeLimits struct {
	Limits  pubbackup.PlatformLimits
	Tenants *platform.Tenants
	// TenantDB devolve o banco do tenant (para a exceção por app e o uso).
	TenantDB func(tenantID string) *db.DB
}

// Mount registra as rotas; guard é o guarda CentralAuth.
func (c *CentralVolumeLimits) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v1/central/volume-limits", guard(http.HandlerFunc(c.get)))
	mux.Handle("PUT /api/v1/central/volume-limits/default", guard(http.HandlerFunc(c.putDefault)))
	mux.Handle("PUT /api/v1/central/tenants/{id}/volume-limit", guard(http.HandlerFunc(c.putTenant)))
	mux.Handle("PUT /api/v1/central/tenants/{id}/apps/{appId}/volume-limit", guard(http.HandlerFunc(c.putApp)))
}

type centralVolumeTenant struct {
	TenantID   string `json:"tenantId"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	LimitBytes *int64 `json:"limitBytes"`
	UsedBytes  int64  `json:"usedBytes"`
}

type centralVolumeLimits struct {
	DefaultBytes int64                 `json:"defaultBytes"`
	Contact      string                `json:"contact"`
	Tenants      []centralVolumeTenant `json:"tenants"`
}

func (c *CentralVolumeLimits) usedBy(ctx context.Context, tenantID string) int64 {
	if c.TenantDB == nil {
		return 0
	}
	d := c.TenantDB(tenantID)
	if d == nil {
		return 0
	}
	var n sql.NullInt64
	if err := d.Read.QueryRowContext(db.WithTenant(ctx, tenantID), `SELECT SUM(volumes_bytes) FROM published_backup_state`).Scan(&n); err != nil {
		return 0
	}
	return n.Int64
}

func (c *CentralVolumeLimits) get(w http.ResponseWriter, r *http.Request) {
	def, contact, err := c.Limits.Defaults(r.Context(), "")
	if err != nil {
		apierr.Write(w, err)
		return
	}
	list, err := c.Tenants.List(r.Context(), "", "")
	if err != nil {
		apierr.Write(w, err)
		return
	}
	out := centralVolumeLimits{DefaultBytes: def, Contact: contact, Tenants: []centralVolumeTenant{}}
	for _, t := range list {
		lim, err := c.Limits.TenantLimit(r.Context(), t.ID)
		if err != nil {
			apierr.Write(w, err)
			return
		}
		out.Tenants = append(out.Tenants, centralVolumeTenant{TenantID: t.ID, Name: t.Name, Slug: t.Slug, LimitBytes: lim, UsedBytes: c.usedBy(r.Context(), t.ID)})
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (c *CentralVolumeLimits) record(r *http.Request, action, target string, details map[string]any) {
	a, _ := CentralAdmin(r.Context())
	email := ""
	if a != nil {
		email = a.Email
	}
	c.Tenants.Record(r.Context(), email, action, target, "", details)
}

func volumeLimitErr(w http.ResponseWriter, err error) {
	var fe *settings.FieldError
	if errors.As(err, &fe) {
		apierr.Write(w, apierr.BadRequest("volume_limit.invalid", map[string]any{"field": fe.Field}))
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		apierr.Write(w, apierr.NotFound())
		return
	}
	apierr.Write(w, err)
}

func (c *CentralVolumeLimits) putDefault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bytes   int64  `json:"bytes"`
		Contact string `json:"contact"`
	}
	if !decode(w, r, &in) {
		return
	}
	old, _, _ := c.Limits.Defaults(r.Context(), "")
	if err := c.Limits.SaveDefaults(r.Context(), in.Bytes, in.Contact); err != nil {
		volumeLimitErr(w, err)
		return
	}
	def, contact, _ := c.Limits.Defaults(r.Context(), "")
	c.record(r, "volume_limit.set", "", map[string]any{"scope": "default", "from": old, "to": def})
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"defaultBytes": def, "contact": contact})
}

func (c *CentralVolumeLimits) putTenant(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bytes *int64 `json:"bytes"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	old, _ := c.Limits.TenantLimit(r.Context(), id)
	if err := c.Limits.SetTenantLimit(r.Context(), id, in.Bytes); err != nil {
		volumeLimitErr(w, err)
		return
	}
	c.record(r, "volume_limit.set", id, map[string]any{"scope": "tenant", "from": old, "to": in.Bytes})
	w.WriteHeader(http.StatusNoContent)
}

func (c *CentralVolumeLimits) putApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bytes *int64 `json:"bytes"`
	}
	if !decode(w, r, &in) {
		return
	}
	tenantID, appID := r.PathValue("id"), r.PathValue("appId")
	if _, err := c.Tenants.Get(r.Context(), tenantID); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	if in.Bytes != nil {
		if err := settings.ValidVolumeLimit(*in.Bytes); err != nil {
			volumeLimitErr(w, err)
			return
		}
	}
	d := c.TenantDB(tenantID)
	tctx := db.WithTenant(r.Context(), tenantID)
	var one int
	if err := d.Read.QueryRowContext(tctx, `SELECT 1 FROM apps WHERE id = ?`, appID).Scan(&one); err != nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	repo := &pubbackup.Repo{DB: d}
	old, _ := repo.Settings(tctx, appID)
	if err := repo.SetLimit(tctx, appID, in.Bytes); err != nil {
		apierr.Write(w, err)
		return
	}
	c.record(r, "volume_limit.set", tenantID, map[string]any{"scope": "app", "appId": appID, "from": old.LimitBytes, "to": in.Bytes})
	w.WriteHeader(http.StatusNoContent)
}
