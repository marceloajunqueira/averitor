package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/averitor/averitor/internal/agentclient"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

// hostsWiring reúne os hosts de ambientes (spec 005): o registro, o roteador de runtime e a colocação.
type hostsWiring struct {
	Store   *wshosts.Store
	Router  *wshosts.Router
	Placer  *wshosts.Placer
	Service workspacesPlacer
	Alerts  *platform.Alerts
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
	return &hostsWiring{Store: store, Router: router, Placer: placer, Service: wshosts.ServiceAdapter{P: placer}, Alerts: alerts}, nil
}
