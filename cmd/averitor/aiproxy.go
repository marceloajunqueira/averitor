package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/aiproxy"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/workspaces"
)

// aiUsageRetention é por quanto tempo os eventos de consumo de IA ficam guardados.
const aiUsageRetention = 365 * 24 * time.Hour

// startAIProxy liga o proxy de IA (AI_PROXY=1): sobe o listener em AI_PROXY_ADDR, entrega ao serviço de ambientes a emissão e a
// revogação de credenciais e registra a retenção dos eventos. Sem a flag, nada disso existe e os ambientes recebem a chave de IA
// como sempre. Devolve a função que o desliga com calma.
func startAIProxy(ctx context.Context, cfg *config.Config, log *slog.Logger, d *db.DB, rt *platform.Runtime, keys aiproxy.KeySource,
	lock *workspaces.Lock, ws *workspaces.Service, sched *scheduler.Scheduler,
	per func(name string, every, timeout time.Duration, run func(ctx context.Context) error)) (func(context.Context) error, error) {
	if !cfg.AIProxy {
		return func(context.Context) error { return nil }, nil
	}
	creds := &aiproxy.Credentials{DB: d}
	events := &aiproxy.Recorder{DB: d, Log: log}
	tenants := newTenantPrefixes(rt)
	proxy := &aiproxy.Server{
		Creds: creds, Keys: keys, Events: events, Log: log,
		Tenant: tenants.Resolve,
		Active: func(_ context.Context, id string) bool {
			return rt.Mode != platform.MultiTenant || rt.Hosts.StateOf(id) == platform.StateActive
		},
		Holder: func(c context.Context, _, workspaceID string) string {
			if h, err := lock.Current(c, workspaceID); err == nil && h != nil {
				return h.UserID
			}
			return ""
		},
	}
	ws.AIProxy = &aiproxy.Delivery{Creds: creds, BaseURL: aiproxy.InternalURL(cfg.AIProxyAddr)}
	go events.Run(ctx)
	per("retencao-ia", 24*time.Hour, 0, func(c context.Context) error {
		_, err := aiproxy.Purge(c, d, tenantOf(c), time.Now().Add(-aiUsageRetention))
		return err
	})
	srv := &http.Server{Addr: cfg.AIProxyAddr, Handler: proxy, ReadHeaderTimeout: 15 * time.Second}
	go func() {
		log.Info("proxy de IA ouvindo", "addr", cfg.AIProxyAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("o proxy de IA parou", "err", err)
		}
	}()
	return func(c context.Context) error {
		err := srv.Shutdown(c)
		done := make(chan struct{})
		go func() { events.Wait(); close(done) }() // Run esvazia a fila quando o contexto da aplicação termina
		select {
		case <-done:
		case <-c.Done():
		}
		return err
	}, nil
}

// tenantPrefixes acha o tenant pelo prefixo do token do proxy. No standalone o tenant é sempre o único; no multi-tenant a
// tabela vem dos tenants ativos e é refeita no máximo a cada 30 s (um tenant novo é aceito logo depois).
type tenantPrefixes struct {
	rt *platform.Runtime

	mu      sync.Mutex
	at      time.Time
	byPrefx map[string]string
}

func newTenantPrefixes(rt *platform.Runtime) *tenantPrefixes { return &tenantPrefixes{rt: rt} }

// Resolve devolve o tenant do prefixo; ok é falso para um prefixo desconhecido.
func (t *tenantPrefixes) Resolve(prefix string) (string, bool) {
	if t.rt.Mode != platform.MultiTenant {
		return t.rt.TenantID, prefix == aiproxy.TenantPrefix(t.rt.TenantID)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byPrefx == nil || time.Since(t.at) > 30*time.Second {
		m := map[string]string{}
		for _, id := range t.rt.TenantIDs(context.Background()) {
			m[aiproxy.TenantPrefix(id)] = id
		}
		t.byPrefx, t.at = m, time.Now()
	}
	id, ok := t.byPrefx[prefix]
	return id, ok
}
