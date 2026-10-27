package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
)

// PlatformTenant é o que a operação global precisa saber de cada tenant.
type PlatformTenant struct {
	ID, Slug, Name, State string
}

// PlatformOpsAPI expõe a operação global (spec 004, US4): o servidor compartilhado e os ambientes de todos os tenants, com
// filtro, ordenação e o desligamento por quem opera a plataforma. As rotas ficam no host da central, no multi-tenant (guarda
// CentralAuth), ou no portal do admin, no standalone (guarda Platform). Nenhuma alteração nas rotas de operação do tenant.
type PlatformOpsAPI struct {
	DB       *db.DB // banco roteado dos tenants
	Apps     *apps.Repo
	Areas    *areas.Repo
	Recipes  *recipes.Repo
	Settings *settings.Service
	// Tenants lista os tenants vivos (no standalone, o único).
	Tenants func(ctx context.Context) ([]PlatformTenant, error)
	// Placements (opcional) devolve, por ambiente, o servidor onde ele vive: appID → {hostID, hostName}.
	Placements func(ctx context.Context) (map[string][2]string, error)
	// Stop desliga o ambiente de forma ordenada pela fila (workspaces.Service.RequestStop).
	Stop func(ctx context.Context, tenantID, appID, reason string) error
	// Notify avisa o admin do tenant e registra na auditoria dele o desligamento feito pela plataforma (FR-021a).
	Notify func(ctx context.Context, tenantID, appName, reason string)
	Audit  *platform.Audit
	// ProtectPercent é o limiar de proteção do servidor (SERVER_PROTECT_PERCENT).
	ProtectPercent int
	HostMemory     func() (total, available uint64, err error)
	HostCPU        func() (percent float64, cores int, err error)
	HostDisk       func() (total, used uint64, err error)
	DataDir        string
	Now            func() time.Time

	mu    sync.Mutex
	cache *envCache
}

type envCache struct {
	at   time.Time
	rows []platformEnv
}

const envCacheTTL = 5 * time.Second

// Mount registra as rotas; guard é o guarda de quem opera a plataforma.
func (a *PlatformOpsAPI) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v1/platform/server", guard(http.HandlerFunc(a.server)))
	mux.Handle("GET /api/v1/platform/environments", guard(http.HandlerFunc(a.environments)))
	mux.Handle("POST /api/v1/platform/environments/{appId}/stop", guard(http.HandlerFunc(a.stop)))
}

func (a *PlatformOpsAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

type platformServer struct {
	HostTotalBytes     int64   `json:"hostTotalBytes"`
	HostUsedBytes      int64   `json:"hostUsedBytes"`
	HostCPUPercent     float64 `json:"hostCpuPercent"`
	HostCPUs           int     `json:"hostCpus"`
	HostDiskTotalBytes int64   `json:"hostDiskTotalBytes"`
	HostDiskUsedBytes  int64   `json:"hostDiskUsedBytes"`
	// MemPercent e DiskPercent são o uso em %; Protecting diz que o servidor passou do limiar e recusa ligar mais ambientes.
	MemPercent     int  `json:"memPercent"`
	DiskPercent    int  `json:"diskPercent"`
	ProtectPercent int  `json:"protectPercent"`
	Protecting     bool `json:"protecting"`
}

func (a *PlatformOpsAPI) server(w http.ResponseWriter, _ *http.Request) {
	s := platformServer{ProtectPercent: a.ProtectPercent}
	mem := a.HostMemory
	if mem == nil {
		mem = metrics.ReadHostMemory
	}
	if total, avail, err := mem(); err == nil && total > 0 {
		s.HostTotalBytes, s.HostUsedBytes = int64(total), int64(total-min(avail, total))
		s.MemPercent = int(s.HostUsedBytes * 100 / s.HostTotalBytes)
	}
	cpu := a.HostCPU
	if cpu == nil {
		cpu = sharedHostCPU.Percent
	}
	if pct, cores, err := cpu(); err == nil && cores > 0 {
		s.HostCPUPercent, s.HostCPUs = pct, cores
	}
	disk := a.HostDisk
	if disk == nil {
		path := a.DataDir
		if path == "" {
			path = "/"
		}
		disk = func() (uint64, uint64, error) { return metrics.ReadDisk(path) }
	}
	if total, used, err := disk(); err == nil && total > 0 {
		s.HostDiskTotalBytes, s.HostDiskUsedBytes = int64(total), int64(used)
		s.DiskPercent = int(s.HostDiskUsedBytes * 100 / s.HostDiskTotalBytes)
	}
	s.Protecting = a.ProtectPercent > 0 && (s.MemPercent >= a.ProtectPercent || s.DiskPercent >= a.ProtectPercent)
	apierr.WriteJSON(w, http.StatusOK, s)
}

type platformEnv struct {
	TenantID       string `json:"tenantId"`
	TenantSlug     string `json:"tenantSlug"`
	TenantName     string `json:"tenantName"`
	AppID          string `json:"appId"`
	AppName        string `json:"appName"`
	State          string `json:"state"`
	MemBytes       int64  `json:"memBytes"`
	CPUMillis      int64  `json:"cpuMillis"`
	DiskBytes      int64  `json:"diskBytes"`
	MemLimitBytes  int64  `json:"memLimitBytes"`
	CPULimitMillis int64  `json:"cpuLimitMillis"`
	DiskLimitBytes int64  `json:"diskLimitBytes"`
	HostID         string `json:"hostId,omitempty"`
	HostName       string `json:"hostName,omitempty"`
}

// collect lê os ambientes ligados de todos os tenants; guarda o resultado por 5 s para a tela não pesar a cada abertura.
func (a *PlatformOpsAPI) collect(ctx context.Context) ([]platformEnv, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.cache; c != nil && a.now().Sub(c.at) < envCacheTTL {
		return c.rows, nil
	}
	tenants, err := a.Tenants(ctx)
	if err != nil {
		return nil, err
	}
	rows := []platformEnv{}
	var placed map[string][2]string
	if a.Placements != nil {
		if placed, err = a.Placements(ctx); err != nil {
			return nil, err
		}
	}
	for _, t := range tenants {
		tctx := orgctx.With(ctx, t.ID)
		list, err := a.Apps.Workspaces(tctx, t.ID)
		if err != nil {
			return nil, err
		}
		st := settings.Defaults()
		if a.Settings != nil {
			if v, err := a.Settings.Get(tctx, t.ID); err == nil {
				st = *v
			}
		}
		for _, ws := range list {
			if ws.State != apps.StateRunning && ws.State != apps.StateStarting {
				continue
			}
			app, err := a.Apps.Get(tctx, t.ID, ws.AppID)
			if err != nil {
				continue
			}
			row := platformEnv{TenantID: t.ID, TenantSlug: t.Slug, TenantName: t.Name, AppID: app.ID, AppName: app.Name, State: ws.State}
			row.HostID, row.HostName = placed[app.ID][0], placed[app.ID][1]
			if ws.State == apps.StateRunning {
				row.MemBytes, row.CPUMillis, row.DiskBytes, _, _ = metrics.Latest(tctx, a.DB, "workspace", ws.ID)
			} else {
				_, _, row.DiskBytes, _, _ = metrics.Latest(tctx, a.DB, "workspace", ws.ID)
			}
			if ver, err := a.Recipes.GetVersion(tctx, app.RecipeVersionID); err == nil {
				if res, err := recipes.ParseResourcesWith(ver.Resources, recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB}); err == nil {
					res = res.WithOverride(app.MemoryMB, app.DiskMB)
					row.MemLimitBytes, row.CPULimitMillis, row.DiskLimitBytes = int64(res.MemoryMB)<<20, int64(res.CPUs*1000), int64(res.DiskMB)<<20
				}
			}
			rows = append(rows, row)
		}
	}
	a.cache = &envCache{at: a.now(), rows: rows}
	return rows, nil
}

func (a *PlatformOpsAPI) invalidate() {
	a.mu.Lock()
	a.cache = nil
	a.mu.Unlock()
}

func (a *PlatformOpsAPI) environments(w http.ResponseWriter, r *http.Request) {
	all, err := a.collect(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	q := r.URL.Query()
	tenant, host := q.Get("tenant"), q.Get("host")
	rows := make([]platformEnv, 0, len(all))
	for _, e := range all {
		if (tenant == "" || e.TenantID == tenant || e.TenantSlug == tenant) && (host == "" || e.HostID == host) {
			rows = append(rows, e)
		}
	}
	key := func(e platformEnv) int64 {
		switch q.Get("sort") {
		case "mem":
			return e.MemBytes
		case "cpu":
			return e.CPUMillis
		case "disk":
			return e.DiskBytes
		}
		return 0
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
	case "tenant":
		sort.SliceStable(rows, func(i, j int) bool {
			return rows[i].TenantSlug+"/"+rows[i].AppName < rows[j].TenantSlug+"/"+rows[j].AppName
		})
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": rows, "total": len(rows)})
}

// stop desliga um ambiente de qualquer tenant, com motivo obrigatório; o admin do tenant é avisado e a ação é auditada nas
// duas pontas.
func (a *PlatformOpsAPI) stop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		apierr.Write(w, apierr.BadRequest("reason_required", nil))
		return
	}
	appID := r.PathValue("appId")
	all, err := a.collect(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	var target *platformEnv
	for i := range all {
		if all[i].AppID == appID {
			target = &all[i]
			break
		}
	}
	if target == nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err := a.Stop(orgctx.With(r.Context(), target.TenantID), target.TenantID, appID, reason); err != nil {
		apierr.Write(w, err)
		return
	}
	a.invalidate()
	actor := "plataforma"
	if ca, ok := CentralAdmin(r.Context()); ok {
		actor = ca.Email
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), platform.AuditEvent{Actor: actor, Action: "environment.stop", TenantID: target.TenantID, TargetType: "app", TargetID: appID, Reason: reason,
			Details: map[string]any{"app": target.AppName}})
	}
	if a.Notify != nil {
		a.Notify(orgctx.With(r.Context(), target.TenantID), target.TenantID, target.AppName, reason)
	}
	w.WriteHeader(http.StatusAccepted)
}
