package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/wshosts"
)

// CentralOpsAPI é a tela Operação da central (spec 006, US3): um card por servidor, o consumo de cada tenant e o histórico de 24 h
// dos servidores. Só o super admin acessa (guarda CentralAuth).
type CentralOpsAPI struct {
	Hosts   *wshosts.Service
	Limits  *tenantlimits.Store
	Tenants *platform.Tenants
}

// RefreshSeconds é o intervalo em que a tela se atualiza sozinha.
const RefreshSeconds = 30

// Mount registra as rotas.
func (a *CentralOpsAPI) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v1/central/operations", guard(http.HandlerFunc(a.operations)))
	mux.Handle("GET /api/v1/central/operations/servers/{id}/history", guard(http.HandlerFunc(a.history)))
}

type opsServer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Memory struct {
		Total    int64 `json:"total"`
		Used     int64 `json:"used"`
		Reserved int64 `json:"reserved"`
		LimitPct int   `json:"limitPct"`
	} `json:"memory"`
	CPU struct {
		Cores   int     `json:"cores"`
		Percent float64 `json:"percent"`
	} `json:"cpu"`
	Disk struct {
		Total    int64 `json:"total"`
		Used     int64 `json:"used"`
		Reserved int64 `json:"reserved"`
		LimitPct int   `json:"limitPct"`
	} `json:"disk"`
	Running    int  `json:"running"`
	Tenants    int  `json:"tenants"`
	Protecting bool `json:"protecting"`
}

type opsTenant struct {
	ID       string             `json:"id"`
	Slug     string             `json:"slug"`
	Name     string             `json:"name"`
	State    string             `json:"state"`
	HostID   string             `json:"hostId"`
	HostName string             `json:"hostName"`
	Usage    *tenantlimits.View `json:"usage"`
}

func (a *CentralOpsAPI) operations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	views, err := a.Hosts.Overview(ctx)
	if err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	servers := make([]opsServer, 0, len(views))
	for _, v := range views {
		s := opsServer{ID: v.ID, Name: v.Name, Kind: v.Kind, State: v.State, Running: v.Running, Tenants: v.Tenants}
		s.Memory.Total, s.Memory.Used, s.Memory.Reserved, s.Memory.LimitPct = v.Memory.Total, v.Memory.Used, v.Memory.Reserved, v.Memory.LimitPct
		s.Disk.Total, s.Disk.Used, s.Disk.Reserved, s.Disk.LimitPct = v.Disk.Total, v.Disk.Used, v.Disk.Reserved, v.Disk.LimitPct
		s.CPU.Cores, s.CPU.Percent = v.CPUs, v.CPUPercent
		s.Protecting = (v.Memory.Total > 0 && v.Memory.Used >= v.Memory.Limit) || (v.Disk.Total > 0 && v.Disk.Used >= v.Disk.Limit)
		servers = append(servers, s)
	}

	list, err := a.Tenants.List(ctx, "", "")
	if err != nil {
		apierr.Write(w, err)
		return
	}
	usage, err := a.Limits.Views(ctx)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	q := r.URL.Query()
	tenantQ, hostQ := strings.ToLower(strings.TrimSpace(q.Get("tenant"))), q.Get("host")
	rows := make([]opsTenant, 0, len(list))
	for _, t := range list {
		if t.State != platform.StateActive && t.State != platform.StateSuspended {
			continue
		}
		if tenantQ != "" && t.ID != tenantQ && !strings.Contains(strings.ToLower(t.Slug), tenantQ) && !strings.Contains(strings.ToLower(t.Name), tenantQ) {
			continue
		}
		if hostQ != "" && t.HostID != hostQ {
			continue
		}
		u := usage[t.ID]
		if u == nil {
			u = &tenantlimits.View{}
		}
		rows = append(rows, opsTenant{ID: t.ID, Slug: t.Slug, Name: t.Name, State: t.State, HostID: t.HostID, HostName: t.HostName, Usage: u})
	}
	key := func(t opsTenant) int64 {
		switch q.Get("sort") {
		case "mem":
			return t.Usage.Memory.Used
		case "cpu":
			return t.Usage.CPU.Used
		}
		return t.Usage.Disk.Used
	}
	switch q.Get("sort") {
	case "mem", "cpu", "disk":
		desc := q.Get("order") != "asc"
		sort.SliceStable(rows, func(i, j int) bool {
			if desc {
				return key(rows[i]) > key(rows[j])
			}
			return key(rows[i]) < key(rows[j])
		})
	default: // "tenant": por nome
		asc := q.Get("order") != "desc"
		sort.SliceStable(rows, func(i, j int) bool {
			if asc {
				return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
			}
			return strings.ToLower(rows[i].Name) > strings.ToLower(rows[j].Name)
		})
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"servers": servers, "tenants": rows, "refreshSeconds": RefreshSeconds})
}

func (a *CentralOpsAPI) history(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if v := r.URL.Query().Get("hours"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			apierr.Write(w, apierr.BadRequest("host.bad_hours", nil))
			return
		}
		hours = n
	}
	id := r.PathValue("id")
	if _, err := a.Hosts.Store.Get(r.Context(), id); err != nil {
		apierr.Write(w, hostError(err))
		return
	}
	samples, err := a.Hosts.Store.Samples(r.Context(), id, hours)
	if err != nil {
		if err == wshosts.ErrBadHours {
			apierr.Write(w, apierr.BadRequest("host.bad_hours", nil))
			return
		}
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"samples": samples})
}
