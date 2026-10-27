package api

import (
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/wshosts"
)

// CentralMoves são as rotas de servidor do tenant e de movimentação do tenant inteiro (spec 006).
type CentralMoves struct {
	Moves   *wshosts.TenantMoveService
	Tenants *platform.Tenants
}

// Mount registra as rotas; guard é o guarda CentralAuth.
func (c *CentralMoves) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	h := func(f http.HandlerFunc) http.Handler { return guard(f) }
	mux.Handle("GET /api/v1/central/tenants/{id}/move/preview", h(c.preview))
	mux.Handle("POST /api/v1/central/tenants/{id}/move", h(c.start))
	mux.Handle("GET /api/v1/central/tenants/{id}/move", h(c.latest))
	mux.Handle("GET /api/v1/central/moves", h(c.list))
	mux.Handle("POST /api/v1/central/tenants/{id}/move/cancel", h(c.cancel))
	mux.Handle("POST /api/v1/central/tenants/{id}/move/confirm-cleanup", h(c.confirmCleanup))
	mux.Handle("POST /api/v1/central/tenants/{id}/server", h(c.reassign))
}

// moveError traduz os erros da movimentação: recusas viram 409 com o motivo; ela já em andamento vira "tenant.moving".
func moveError(err error) error {
	var mr *wshosts.MoveRefusedError
	switch {
	case errors.As(err, &mr):
		if mr.Reason == "active_move" {
			return apierr.Conflict("tenant.moving", nil)
		}
		return apierr.Conflict("tenant.move_refused", map[string]any{"reason": mr.Reason})
	case errors.Is(err, wshosts.ErrMoveNotFound), errors.Is(err, wshosts.ErrNotFound):
		return apierr.NotFound()
	}
	return hostError(err)
}

func (c *CentralMoves) actor(r *http.Request) string {
	a, _ := CentralAdmin(r.Context())
	return a.Email
}

func (c *CentralMoves) record(r *http.Request, action, tenantID string, details map[string]any) {
	if c.Tenants != nil {
		c.Tenants.Record(r.Context(), c.actor(r), action, tenantID, "", details)
	}
}

func (c *CentralMoves) preview(w http.ResponseWriter, r *http.Request) {
	pv, err := c.Moves.Preview(r.Context(), r.PathValue("id"), r.URL.Query().Get("to"))
	if err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, pv)
}

func (c *CentralMoves) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To      string `json:"to"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm {
		apierr.Write(w, apierr.BadRequest("tenant.move_refused", map[string]any{"reason": "confirm"}))
		return
	}
	id := r.PathValue("id")
	mv, err := c.Moves.Start(r.Context(), c.actor(r), id, in.To)
	if err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	c.record(r, "tenant.move.start", id, map[string]any{"from": mv.From, "to": mv.To, "apps": mv.AppsTotal, "bytes": mv.BytesTotal})
	apierr.WriteJSON(w, http.StatusAccepted, mv)
}

func (c *CentralMoves) latest(w http.ResponseWriter, r *http.Request) {
	mv, err := c.Moves.Latest(r.Context(), r.PathValue("id"))
	if err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, mv)
}

func (c *CentralMoves) list(w http.ResponseWriter, r *http.Request) {
	items, err := c.Moves.List(r.Context())
	if err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (c *CentralMoves) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := c.Moves.Cancel(r.Context(), id); err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	c.record(r, "tenant.move.cancel", id, nil)
	c.latest(w, r)
}

func (c *CentralMoves) confirmCleanup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := c.Moves.ConfirmCleanup(r.Context(), id); err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	c.record(r, "tenant.move.cleanup", id, nil)
	c.latest(w, r)
}

func (c *CentralMoves) reassign(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To      string `json:"to"`
		Confirm string `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	tn, err := c.Tenants.Get(r.Context(), id)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	if platform.NormalizeSlug(in.Confirm) != tn.Slug {
		apierr.Write(w, tenantErr(platform.ErrConfirmMismatch))
		return
	}
	if err := c.Moves.Reassign(r.Context(), id, in.To); err != nil {
		apierr.Write(w, moveError(err))
		return
	}
	c.record(r, "tenant.server.reassign", id, map[string]any{"from": tn.HostID, "to": in.To})
	got, _ := c.Tenants.Get(r.Context(), id)
	apierr.WriteJSON(w, http.StatusOK, got)
}
