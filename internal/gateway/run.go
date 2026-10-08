package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// Config é a configuração do processo `craftero gateway` (variáveis CRAFTERO_GATEWAY_*).
type Config struct {
	Listen     string
	ControlURL string
	ConsoleURL string
	Token      string
	Key        []byte
	Secure     bool
	DataDir    string
}

// ConfigFromEnv lê e valida a configuração.
func ConfigFromEnv(getenv func(string) string) (*Config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := &Config{
		Listen:     get("CRAFTERO_GATEWAY_LISTEN", ":8081"),
		ControlURL: strings.TrimRight(get("CRAFTERO_GATEWAY_CONTROL_URL", ""), "/"),
		ConsoleURL: strings.TrimRight(get("CRAFTERO_GATEWAY_CONSOLE_URL", ""), "/"),
		Token:      get("CRAFTERO_GATEWAY_TOKEN", ""),
		Key:        []byte(get("CRAFTERO_GATEWAY_KEY", "")),
		Secure:     !strings.EqualFold(get("CRAFTERO_GATEWAY_SECURE_COOKIES", "true"), "false"),
		DataDir:    get("CRAFTERO_GATEWAY_DATA_DIR", "/data/gateway"),
	}
	var errs []error
	for k, v := range map[string]string{"CRAFTERO_GATEWAY_CONTROL_URL": c.ControlURL, "CRAFTERO_GATEWAY_CONSOLE_URL": c.ConsoleURL, "CRAFTERO_GATEWAY_TOKEN": c.Token} {
		if v == "" {
			errs = append(errs, errors.New(k+" é obrigatória"))
		}
	}
	if len(c.Key) < MinKeyBytes {
		errs = append(errs, errors.New("CRAFTERO_GATEWAY_KEY deve ter ao menos 32 bytes"))
	}
	return c, errors.Join(errs...)
}

// Run sobe o gateway e bloqueia até receber o sinal de parada.
func Run(cfg *Config, log *slog.Logger) error {
	keys, err := NewKeys(cfg.Key)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store := NewStore(cfg.DataDir)
	client := &Client{ControlURL: cfg.ControlURL, Token: cfg.Token}
	srv := &Server{Store: store, Keys: keys, ConsoleURL: cfg.ConsoleURL, Secure: cfg.Secure, Log: log,
		Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 5 * time.Minute}}

	go store.Sync(ctx, client, func(err error) {
		log.Warn("não foi possível atualizar o snapshot de acesso; mantendo o último", "err", err)
	})
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := client.Heartbeat(ctx, store.Version(), srv.Seen(time.Now().Add(-10*time.Minute))); err != nil && ctx.Err() == nil {
					log.Warn("heartbeat não entregue", "err", err)
				}
			}
		}
	}()

	hs := &http.Server{Addr: cfg.Listen, Handler: srv, ReadHeaderTimeout: 15 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("gateway no ar", "listen", cfg.Listen, "snapshotRestaurado", store.Ready())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return hs.Shutdown(sctx)
	}
}
