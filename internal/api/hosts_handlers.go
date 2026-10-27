package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/wshosts"
)

// HostsAPI expõe os hosts de ambientes (spec 005) a quem opera a plataforma: o super admin na central e, no standalone, o
// admin da instalação. Credenciais nunca saem daqui: o token só aparece na resposta do cadastro e da troca de credenciais.
type HostsAPI struct {
	Svc    *wshosts.Service
	Audit  *platform.Audit
	Alerts *platform.Alerts
}

// Mount registra as rotas; guard é o guarda de quem opera a plataforma.
func (a *HostsAPI) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	h := func(f http.HandlerFunc) http.Handler { return guard(f) }
	mux.Handle("GET /api/v1/platform/hosts", h(a.list))
	mux.Handle("POST /api/v1/platform/hosts", h(a.create))
	mux.Handle("GET /api/v1/platform/hosts/{id}", h(a.get))
	mux.Handle("PATCH /api/v1/platform/hosts/{id}", h(a.patch))
	mux.Handle("DELETE /api/v1/platform/hosts/{id}", h(a.remove))
	mux.Handle("POST /api/v1/platform/hosts/{id}/test", h(a.test))
	mux.Handle("PUT /api/v1/platform/hosts/{id}/state", h(a.setState))
	mux.Handle("POST /api/v1/platform/hosts/{id}/lost", h(a.lost))
	mux.Handle("POST /api/v1/platform/hosts/{id}/credentials", h(a.credentials))
	mux.Handle("GET /api/v1/platform/tenants/{tenantId}/hosts", h(a.getRules))
	mux.Handle("PUT /api/v1/platform/tenants/{tenantId}/hosts", h(a.putRules))
	mux.Handle("GET /api/v1/platform/alerts", h(a.alerts))
	mux.Handle("POST /api/v1/platform/alerts/{id}/read", h(a.alertRead))
}

// MountStandalone adapta Mount às rotas do tenant único (guarda Platform).
func (a *HostsAPI) MountStandalone(mux *http.ServeMux, g Guards) { a.Mount(mux, g.Platform) }

// actor identifica quem fez a ação: o super admin da central ou o admin da instalação.
func hostActor(r *http.Request) string {
	if ca, ok := CentralAdmin(r.Context()); ok {
		return ca.Email
	}
	if u, ok := auth.FromContext(r.Context()); ok {
		return u.Email
	}
	return "plataforma"
}

func (a *HostsAPI) audit(r *http.Request, action, hostID string, details map[string]any) {
	if a.Audit == nil {
		return
	}
	_ = a.Audit.Record(r.Context(), platform.AuditEvent{Actor: hostActor(r), Action: action, TargetType: "host", TargetID: hostID, Details: details})
}

// hostError traduz os erros do registro em erros de API; o resto vira erro interno (a mensagem nunca vai à resposta).
func hostError(err error) error {
	switch {
	case errors.Is(err, wshosts.ErrNotFound):
		return apierr.NotFound()
	case errors.Is(err, wshosts.ErrNameTaken):
		return apierr.Conflict("host.name_taken", nil)
	case errors.Is(err, wshosts.ErrDuplicate):
		return apierr.Conflict("host.duplicate", nil)
	case errors.Is(err, wshosts.ErrBadAddress):
		return apierr.BadRequest("host.bad_address", nil)
	case errors.Is(err, wshosts.ErrLimitRange):
		return apierr.BadRequest("host.limit_range", nil)
	case errors.Is(err, wshosts.ErrBadState):
		return apierr.BadRequest("host.bad_state", nil)
	case errors.Is(err, wshosts.ErrHasPlacements):
		return apierr.Conflict("host.has_environments", nil)
	case errors.Is(err, wshosts.ErrLocalFixed):
		return apierr.Conflict("host.local_fixed", nil)
	case errors.Is(err, wshosts.ErrIsLost):
		return apierr.Conflict("host.lost", nil)
	case errors.Is(err, wshosts.ErrNeedsTestable):
		return apierr.BadRequest("host.not_remote", nil)
	case errors.Is(err, wshosts.ErrConfirmName):
		return apierr.BadRequest("host.confirm_name", nil)
	case errors.Is(err, wshosts.ErrReasonNeeded):
		return apierr.BadRequest("host.reason_needed", nil)
	case errors.Is(err, wshosts.ErrTestFailed):
		return apierr.Conflict("host.not_ready", nil)
	}
	return err
}

func (a *HostsAPI) list(w http.ResponseWriter, r *http.Request) {
	views, err := a.Svc.Overview(r.Context())
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"hosts": views, "apiVersion": wshosts.APIVersion})
}

func (a *HostsAPI) get(w http.ResponseWriter, r *http.Request) {
	v, err := a.Svc.ViewByID(r.Context(), r.PathValue("id"))
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *HostsAPI) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string `json:"name"`
		Address      string `json:"address"`
		MemLimitPct  int    `json:"memLimitPct"`
		DiskLimitPct int    `json:"diskLimitPct"`
	}
	if !decode(w, r, &in) {
		return
	}
	h, info, err := a.Svc.Create(r.Context(), in.Name, in.Address, in.MemLimitPct, in.DiskLimitPct)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.create", h.ID, map[string]any{"name": h.Name})
	v, _ := a.Svc.ViewByID(r.Context(), h.ID)
	// o token e o ambiente de instalação aparecem só nesta resposta
	apierr.WriteJSON(w, http.StatusCreated, map[string]any{"host": v, "install": info})
}

func (a *HostsAPI) patch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         *string `json:"name"`
		Address      *string `json:"address"`
		MemLimitPct  *int    `json:"memLimitPct"`
		DiskLimitPct *int    `json:"diskLimitPct"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.Address != nil {
		addr, err := wshosts.NormalizeAddress(*in.Address)
		if err != nil {
			apierr.Write(w, hostError(err))
			return
		}
		in.Address = &addr
	}
	if err := a.Svc.Store.Update(r.Context(), id, in.Name, in.Address, in.MemLimitPct, in.DiskLimitPct); err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.update", id, map[string]any{"name": in.Name != nil, "address": in.Address != nil, "limits": in.MemLimitPct != nil || in.DiskLimitPct != nil})
	v, err := a.Svc.ViewByID(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *HostsAPI) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h, err := a.Svc.Store.Get(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	if err := a.Svc.Store.Delete(r.Context(), id); err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.delete", id, map[string]any{"name": h.Name})
	w.WriteHeader(http.StatusNoContent)
}

func (a *HostsAPI) test(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := a.Svc.Test(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.test", id, map[string]any{"ok": res.OK})
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (a *HostsAPI) setState(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State string `json:"state"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	res, err := a.Svc.SetState(r.Context(), id, in.State)
	if errors.Is(err, wshosts.ErrTestFailed) && res != nil {
		// o corpo traz o resultado do teste que reprovou o host, para a tela mostrar o motivo
		apierr.WriteJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "host.not_ready"}, "test": res})
		return
	}
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.state", id, map[string]any{"state": in.State})
	v, err := a.Svc.ViewByID(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *HostsAPI) credentials(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	info, err := a.Svc.RotateCredentials(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	a.audit(r, "host.credentials", id, nil)
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"install": info})
}

func (a *HostsAPI) alerts(w http.ResponseWriter, r *http.Request) {
	if a.Alerts == nil {
		apierr.WriteJSON(w, http.StatusOK, map[string]any{"alerts": []platform.Alert{}})
		return
	}
	unread := strings.EqualFold(r.URL.Query().Get("unread"), "true")
	list, err := a.Alerts.List(r.Context(), unread, 100)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"alerts": list})
}

func (a *HostsAPI) alertRead(w http.ResponseWriter, r *http.Request) {
	if a.Alerts == nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err := a.Alerts.MarkRead(r.Context(), r.PathValue("id")); err != nil {
		apierr.Write(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *HostsAPI) getRules(w http.ResponseWriter, r *http.Request) {
	rules, err := a.Svc.Store.RulesOf(r.Context(), r.PathValue("tenantId"))
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, rules)
}

// putRules grava os hosts permitidos e os exclusivos do tenant; vale só para colocações novas e nunca move nem desliga nada.
func (a *HostsAPI) putRules(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Allow     []string `json:"allow"`
		Exclusive []string `json:"exclusive"`
	}
	if !decode(w, r, &in) {
		return
	}
	tenant := r.PathValue("tenantId")
	if err := a.Svc.Store.SetRules(r.Context(), tenant, in.Allow, in.Exclusive); err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), platform.AuditEvent{Actor: hostActor(r), Action: "host.rules", TenantID: tenant, TargetType: "tenant", TargetID: tenant,
			Details: map[string]any{"allow": len(in.Allow), "exclusive": len(in.Exclusive)}})
	}
	rules, err := a.Svc.Store.RulesOf(r.Context(), tenant)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, rules)
}

// lost declara o host perdido (irreversível): confirmação pelo nome e motivo obrigatório.
func (a *HostsAPI) lost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
		Reason  string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if err := a.Svc.MarkLost(r.Context(), id, in.Confirm, in.Reason); err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), platform.AuditEvent{Actor: hostActor(r), Action: "host.lost", TargetType: "host", TargetID: id, Reason: strings.TrimSpace(in.Reason)})
	}
	v, err := a.Svc.ViewByID(r.Context(), id)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}
