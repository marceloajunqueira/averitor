package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/tenantlimits"
)

// CentralLimits são as rotas da cota de um tenant (spec 006): limites globais de memória, CPU, disco e de ambientes.
type CentralLimits struct {
	Limits  *tenantlimits.Store
	Tenants *platform.Tenants
	// Overcommit (opcional) é chamado depois de salvar, para avisar a central se as cotas passam da capacidade do servidor.
	Overcommit func(r *http.Request, o tenantlimits.Overcommit)
}

// Mount registra as rotas; guard é o guarda CentralAuth.
func (c *CentralLimits) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v1/central/tenants/{id}/limits", guard(http.HandlerFunc(c.get)))
	mux.Handle("PUT /api/v1/central/tenants/{id}/limits", guard(http.HandlerFunc(c.put)))
}

type limitsResponse struct {
	Limits     tenantlimits.Limits      `json:"limits"`
	Usage      *tenantlimits.View       `json:"usage"`
	OverLimit  bool                     `json:"overLimit"`
	Overcommit *tenantlimits.Overcommit `json:"overcommit"`
}

func (c *CentralLimits) respond(r *http.Request, id string) (*limitsResponse, error) {
	v, err := c.Limits.View(r.Context(), id)
	if err != nil {
		return nil, err
	}
	out := &limitsResponse{Limits: v.Limits, Usage: v, OverLimit: v.OverLimit}
	if tn, err := c.Tenants.Get(r.Context(), id); err == nil {
		if o, err := c.Limits.OvercommitOf(r.Context(), tn.HostID); err == nil {
			out.Overcommit = o
		}
	}
	return out, nil
}

func (c *CentralLimits) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := c.Tenants.Get(r.Context(), id); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	res, err := c.respond(r, id)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (c *CentralLimits) put(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Limits tenantlimits.Limits `json:"limits"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if _, err := c.Tenants.Get(r.Context(), id); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	if err := in.Limits.Validate(); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	a, _ := CentralAdmin(r.Context())
	if err := c.Limits.Put(r.Context(), id, in.Limits, a.Email); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	c.Tenants.Record(r.Context(), a.Email, "tenant.limits", id, "", limitsDetails(in.Limits))
	res, err := c.respond(r, id)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	if res.Overcommit != nil && c.Overcommit != nil {
		c.Overcommit(r, *res.Overcommit)
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

// limitsDetails é o que a auditoria guarda de uma mudança de cota: só os valores definidos (não há segredos).
func limitsDetails(l tenantlimits.Limits) map[string]any {
	out := map[string]any{}
	for k, v := range map[string]*int64{"memoryMb": l.MemoryMB, "cpuMillis": l.CPUMillis, "diskMb": l.DiskMB, "maxRunning": l.MaxRunning, "maxCreated": l.MaxCreated} {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}
