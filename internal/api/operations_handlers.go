package api

import (
	"context"
	"net/http"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/workspaces"
)

// OperationsAPI expõe o painel de operação e os alertas (admin).
type OperationsAPI struct {
	DB       *db.DB
	Apps     *apps.Repo
	Areas    *areas.Repo
	Recipes  *recipes.Repo
	Settings *settings.Service
	Lock     *workspaces.Lock
	Alerts   *alerts.Service
	Queue    *jobs.Queue
	Now      func() time.Time
	// HostMemory devolve a memória total e a disponível do servidor; padrão: /proc/meminfo.
	HostMemory func() (total, available uint64, err error)
	// HostCPU devolve o uso de CPU da máquina (0 a 100) e o número de núcleos; padrão: /proc/stat.
	HostCPU func() (percent float64, cores int, err error)
	// DataDir é onde está o /data do Averitor; o disco do servidor é o do sistema de arquivos dele.
	DataDir string
	// HostDisk devolve o tamanho total e o espaço em uso do disco; padrão: o de DataDir.
	HostDisk func() (total, used uint64, err error)
	// Quota (opcional, só no multi-tenant) devolve a cota e o consumo do tenant. Com ele definido, a resposta traz `quota` e omite
	// `server`: quem usa o produto num tenant nunca vê dados do servidor (spec 006, FR-019).
	Quota func(ctx context.Context, tenantID string) (*tenantlimits.View, bool)
}

// Mount registra as rotas.
func (a *OperationsAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/operations", g.Admin(http.HandlerFunc(a.operations)))
	mux.Handle("GET /api/v1/operations/history", g.Admin(http.HandlerFunc(a.history)))
	mux.Handle("GET /api/v1/queue", g.Admin(http.HandlerFunc(a.queue)))
	mux.Handle("GET /api/v1/alerts", g.Admin(http.HandlerFunc(a.listAlerts)))
	mux.Handle("POST /api/v1/alerts/{id}/read", g.Admin(http.HandlerFunc(a.readAlert)))
}

type workspaceOps struct {
	AppID          string         `json:"appId"`
	AppName        string         `json:"appName"`
	AreaName       string         `json:"areaName"`
	State          string         `json:"state"`
	InUseBy        string         `json:"inUseBy,omitempty"`
	Activity       *jobs.Activity `json:"activity,omitempty"`
	TTLStartedAt   string         `json:"ttlStartedAt,omitempty"`
	TTLEndsAt      string         `json:"ttlEndsAt,omitempty"`
	MemBytes       int64          `json:"memBytes"`
	CPUMillis      int64          `json:"cpuMillis"`
	MemLimitBytes  int64          `json:"memLimitBytes"`
	CPULimitMillis int64          `json:"cpuLimitMillis"`
	DiskBytes      int64          `json:"diskBytes"`
	DiskMeasuredAt string         `json:"diskMeasuredAt,omitempty"`
	DiskLimitBytes int64          `json:"diskLimitBytes"`
	WorkspaceID    string         `json:"workspaceId"`
}

type operationsResponse struct {
	Running    int            `json:"running"`
	Max        int            `json:"max"`
	Server     *serverOps     `json:"server,omitempty"`
	Quota      *quotaOps      `json:"quota,omitempty"`
	Workspaces []workspaceOps `json:"workspaces"`
}

// quotaOps é a cota do tenant na Operação: hasLimits=false quando nenhum limite está definido (a tela mostra o consumo e "sem limite").
type quotaOps struct {
	HasLimits bool               `json:"hasLimits"`
	Usage     *tenantlimits.View `json:"usage"`
}

// serverOps: memBytes e cpuMillis são do processo do Averitor; hostTotalBytes e hostUsedBytes, do servidor inteiro.
// sharedHostCPU guarda a leitura anterior de /proc/stat entre as chamadas do painel.
var sharedHostCPU = &metrics.HostCPU{}

type serverOps struct {
	MemBytes       int64 `json:"memBytes"`
	CPUMillis      int64 `json:"cpuMillis"`
	HostTotalBytes int64 `json:"hostTotalBytes"`
	HostUsedBytes  int64 `json:"hostUsedBytes"`
	// HostCPUPercent é o uso de CPU da máquina inteira (0 a 100) e HostCPUs, o número de núcleos.
	HostCPUPercent     float64 `json:"hostCpuPercent"`
	HostCPUs           int     `json:"hostCpus"`
	HostDiskTotalBytes int64   `json:"hostDiskTotalBytes"`
	HostDiskUsedBytes  int64   `json:"hostDiskUsedBytes"`
}

func (a *OperationsAPI) operations(w http.ResponseWriter, r *http.Request) {
	ctx, org := r.Context(), orgOf(r)
	st, err := a.Settings.Get(ctx, org)
	if err != nil {
		writeErr(w, err)
		return
	}
	wss, err := a.Apps.Workspaces(ctx, org)
	if err != nil {
		writeErr(w, err)
		return
	}
	names := map[string]string{}
	if list, err := a.Areas.List(ctx, org); err == nil {
		for _, ar := range list {
			names[ar.ID] = ar.Name
		}
	}
	resp := operationsResponse{Max: st.MaxRunning, Workspaces: []workspaceOps{}}
	if a.Quota != nil {
		if v, ok := a.Quota(ctx, org); ok && v != nil {
			resp.Quota = &quotaOps{HasLimits: v.HasLimits, Usage: v}
		} else {
			resp.Quota = &quotaOps{Usage: &tenantlimits.View{}}
		}
	} else {
		srv, err := a.serverOps(ctx)
		if err != nil {
			writeErr(w, err)
			return
		}
		resp.Server = srv
	}
	for _, ws := range wss {
		app, err := a.Apps.Get(ctx, org, ws.AppID)
		if err != nil {
			continue
		}
		row := workspaceOps{AppID: app.ID, AppName: app.Name, AreaName: names[app.AreaID], State: ws.State, TTLStartedAt: ws.TTLStartedAt, WorkspaceID: ws.ID}
		if a.Queue != nil {
			row.Activity = a.Queue.ActivityOf(app.ID)
		}
		if ws.State == apps.StateRunning || ws.State == apps.StateStarting {
			resp.Running++
		}
		if ws.TTLStartedAt != "" {
			if t, err := time.Parse(time.RFC3339Nano, ws.TTLStartedAt); err == nil {
				row.TTLEndsAt = t.Add(time.Duration(st.TTLMinutes) * time.Minute).UTC().Format(time.RFC3339)
			}
		}
		if h, err := a.Lock.Current(ctx, ws.ID); err == nil && h != nil {
			row.InUseBy = h.Name
		}
		row.MemBytes, row.CPUMillis, row.DiskBytes, row.DiskMeasuredAt, err = metrics.Latest(ctx, a.DB, "workspace", ws.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		// a última amostra de um ambiente parado é de quando ele rodou; memória e CPU só valem com o ambiente ligado
		if ws.State != apps.StateRunning {
			row.MemBytes, row.CPUMillis = 0, 0
		}
		if ver, err := a.Recipes.GetVersion(ctx, app.RecipeVersionID); err == nil {
			if res, err := recipes.ParseResourcesWith(ver.Resources, recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB}); err == nil {
				res = res.WithOverride(app.MemoryMB, app.DiskMB)
				row.DiskLimitBytes = int64(res.DiskMB) << 20
				row.MemLimitBytes = int64(res.MemoryMB) << 20
				row.CPULimitMillis = int64(res.CPUs * 1000)
			}
		}
		resp.Workspaces = append(resp.Workspaces, row)
	}
	apierr.WriteJSON(w, http.StatusOK, resp)
}

// serverOps lê o servidor compartilhado (standalone): o processo do Averitor e a máquina inteira.
func (a *OperationsAPI) serverOps(ctx context.Context) (*serverOps, error) {
	var srv serverOps
	var err error
	srv.MemBytes, srv.CPUMillis, _, _, err = metrics.Latest(ctx, a.DB, "server", "")
	if err != nil {
		return nil, err
	}
	hostMem := a.HostMemory
	if hostMem == nil {
		hostMem = metrics.ReadHostMemory
	}
	if total, avail, err := hostMem(); err == nil && total > 0 {
		srv.HostTotalBytes, srv.HostUsedBytes = int64(total), int64(total-min(avail, total))
	}
	hostCPU := a.HostCPU
	if hostCPU == nil {
		hostCPU = sharedHostCPU.Percent
	}
	if pct, cores, err := hostCPU(); err == nil && cores > 0 {
		srv.HostCPUPercent, srv.HostCPUs = pct, cores
	}
	hostDisk := a.HostDisk
	if hostDisk == nil {
		path := a.DataDir
		if path == "" {
			path = "/"
		}
		hostDisk = func() (uint64, uint64, error) { return metrics.ReadDisk(path) }
	}
	if total, used, err := hostDisk(); err == nil && total > 0 {
		srv.HostDiskTotalBytes, srv.HostDiskUsedBytes = int64(total), int64(used)
	}
	return &srv, nil
}

func (a *OperationsAPI) history(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, k := range []string{"from", "to"} {
		if v := q.Get(k); v != "" {
			if _, err := time.Parse(time.RFC3339, v); err != nil {
				apierr.Write(w, apierr.BadRequest("", nil))
				return
			}
		}
	}
	if s := q.Get("scope"); s != "" && s != "server" && s != "workspace" {
		apierr.Write(w, apierr.BadRequest("", nil))
		return
	}
	list, err := metrics.History(r.Context(), a.DB, orgOf(r), q.Get("scope"), q.Get("workspaceId"), q.Get("from"), q.Get("to"))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

func (a *OperationsAPI) listAlerts(w http.ResponseWriter, r *http.Request) {
	unreadOnly := r.URL.Query().Get("unread") == "1"
	list, err := a.Alerts.List(r.Context(), orgOf(r), unreadOnly, 100)
	if err != nil {
		writeErr(w, err)
		return
	}
	n, err := a.Alerts.UnreadCount(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"alerts": list, "unread": n})
}

func (a *OperationsAPI) readAlert(w http.ResponseWriter, r *http.Request) {
	if err := a.Alerts.MarkRead(r.Context(), orgOf(r), r.PathValue("id"), actorOf(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// queue mostra a fila dos processos pesados: quantos rodam e quantos esperam em cada classe.
func (a *OperationsAPI) queue(w http.ResponseWriter, _ *http.Request) {
	stats := []jobs.ClassStats{}
	if a.Queue != nil {
		stats = a.Queue.Stats()
	}
	apierr.WriteJSON(w, http.StatusOK, stats)
}
