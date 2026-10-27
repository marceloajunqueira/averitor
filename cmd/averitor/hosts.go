package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/averitor/averitor/internal/agentclient"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/wshosts"
)

// hostsWiring reúne os hosts de ambientes (spec 005): o registro, o roteador de runtime e a colocação.
type hostsWiring struct {
	Store   *wshosts.Store
	Router  *wshosts.Router
	Placer  *wshosts.Placer
	Health  *wshosts.Health
	Service workspacesPlacer
	Alerts  *platform.Alerts
	// CleanupOld apaga as cópias antigas que esperam confirmação de um movimento (definido junto do MoveService).
	CleanupOld func(ctx context.Context, appID string) error
}

// workspacesPlacer é o wshosts.ServiceAdapter (workspaces.Placer).
type workspacesPlacer = wshosts.ServiceAdapter

func newHostsWiring(ctx context.Context, cfg *config.Config, log *slog.Logger, rt *platform.Runtime, local *docker.Client) (*hostsWiring, error) {
	store := &wshosts.Store{DB: rt.Plat, DefaultLimitPct: cfg.ServerProtectPercent}
	if err := store.EnsureLocal(ctx); err != nil {
		return nil, fmt.Errorf("registrar o servidor local de ambientes: %w", err)
	}
	alerts := &platform.Alerts{DB: rt.Plat}
	router := &wshosts.Router{Store: store, Local: wshosts.Local{Client: local}, Log: log}
	router.Dial = func(h *wshosts.Host) (wshosts.HostRuntime, error) {
		token, err := rt.Keyring.Platform().Open(ctx, h.SecretEnc)
		if err != nil {
			return nil, fmt.Errorf("abrir as credenciais do host")
		}
		return agentclient.New(h.ID, h.Address, string(token), nil)
	}
	placer := &wshosts.Placer{
		Store:   store,
		Runtime: func(id string) (wshosts.HostRuntime, error) { return router.RuntimeOfHost(ctx, id) },
		Alert: func(ctx context.Context, kind, severity, key string, params map[string]any) {
			if _, err := alerts.Create(ctx, platform.Alert{Kind: kind, Severity: severity, MessageKey: key, Params: params}); err != nil {
				log.Warn("não foi possível gravar o alerta de host", "kind", kind, "err", err)
			}
		},
		Log: log,
	}
	health := &wshosts.Health{Store: store, Router: router, Alert: placer.Alert, Log: log, Workers: cfg.Hosts.Workers, Interval: cfg.Hosts.HealthInterval, FailThreshold: cfg.Hosts.FailThreshold}
	health.OnRecovered = func(ctx context.Context, h *wshosts.Host) { health.ReconcileHost(ctx, h) }
	return &hostsWiring{Store: store, Router: router, Placer: placer, Health: health, Service: wshosts.ServiceAdapter{P: placer}, Alerts: alerts}, nil
}

// backfillPlacements cria a colocação, no servidor local, dos ambientes que já existiam antes dos hosts (FR-004): com os limites
// efetivos de hoje e o estado atual, para a reserva do servidor local incluir o que já roda. Não altera colocações existentes.
func (h *hostsWiring) backfillPlacements(ctx context.Context, multi bool, rt *platform.Runtime, appRepo *apps.Repo, recipeRepo *recipes.Repo, settingsSvc *settings.Service) error {
	var list []wshosts.BackfillApp
	var firstErr error
	forTenants(ctx, multi, rt, func(ctx context.Context) {
		org, ok := orgctx.ID(ctx)
		if !ok {
			return
		}
		wss, err := appRepo.Workspaces(ctx, org)
		if err != nil {
			firstErr = err
			return
		}
		st, err := settingsSvc.Get(ctx, org)
		if err != nil {
			firstErr = err
			return
		}
		def := recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB}
		for _, ws := range wss {
			if ws.State != apps.StateRunning && ws.LastActivityAt == "" {
				continue // nunca ligou: o host dele ainda será escolhido no primeiro start
			}
			app, err := appRepo.Get(ctx, org, ws.AppID)
			if err != nil {
				continue
			}
			res := def
			if ver, err := recipeRepo.GetVersion(ctx, app.RecipeVersionID); err == nil {
				if r, err := recipes.ParseResourcesWith(ver.Resources, def); err == nil {
					res = r
				}
			}
			res = res.WithOverride(app.MemoryMB, app.DiskMB)
			list = append(list, wshosts.BackfillApp{TenantID: org, AppID: app.ID, MemBytes: int64(res.MemoryMB) << 20, DiskBytes: int64(res.DiskMB) << 20, CPUMillis: int64(res.CPUs * 1000), Running: ws.State == apps.StateRunning})
		}
	})
	if err := h.Store.Backfill(ctx, list); err != nil {
		return err
	}
	return firstErr
}
