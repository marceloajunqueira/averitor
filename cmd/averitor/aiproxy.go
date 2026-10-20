package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/averitor/averitor/internal/aiproxy"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/workspaces"
)

// aiUsageRetention é por quanto tempo os eventos de consumo de IA ficam guardados.
const aiUsageRetention = 365 * 24 * time.Hour

// startAIProxy liga o proxy de IA (AI_PROXY=1): sobe o listener em AI_PROXY_ADDR, entrega ao serviço de ambientes a emissão e a
// revogação de credenciais e registra a retenção dos eventos. Sem a flag, nada disso existe e os ambientes recebem a chave de IA
// como sempre. Devolve a função que o desliga com calma.
func startAIProxy(ctx context.Context, cfg *config.Config, log *slog.Logger, d *db.DB, tenantID string, keys aiproxy.KeySource,
	lock *workspaces.Lock, ws *workspaces.Service, sched *scheduler.Scheduler) (func(context.Context) error, error) {
	if !cfg.AIProxy {
		return func(context.Context) error { return nil }, nil
	}
	creds := &aiproxy.Credentials{DB: d}
	events := &aiproxy.Recorder{DB: d, Log: log}
	prefix := aiproxy.TenantPrefix(tenantID)
	proxy := &aiproxy.Server{
		Creds: creds, Keys: keys, Events: events, Log: log,
		Tenant: func(p string) (string, bool) { return tenantID, p == prefix },
		Holder: func(c context.Context, _, workspaceID string) string {
			if h, err := lock.Current(c, workspaceID); err == nil && h != nil {
				return h.UserID
			}
			return ""
		},
	}
	ws.AIProxy = &aiproxy.Delivery{Creds: creds, BaseURL: aiproxy.InternalURL(cfg.AIProxyAddr)}
	go events.Run(ctx)
	sched.Register("retencao-ia", 24*time.Hour, func(c context.Context) error {
		_, err := aiproxy.Purge(c, d, tenantID, time.Now().Add(-aiUsageRetention))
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
