package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/agent"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

// minAgentTokenBytes é o tamanho mínimo do AGENT_TOKEN (o que a central gera tem 32 bytes em base64).
const minAgentTokenBytes = 32

// runAgent é o subcomando `averitor agent`: o agente de um host remoto de ambientes (spec 005). Só abre o cliente Docker e
// duas portas HTTP internas (a API do agente e o encaminhador de IA); não abre bancos nem carrega o resto do Averitor.
func runAgent(ctx context.Context, log *slog.Logger, getenv func(string) string) error {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	token := strings.TrimSpace(getenv("AGENT_TOKEN"))
	if len(token) < minAgentTokenBytes {
		return fmt.Errorf("AGENT_TOKEN é obrigatório e deve ter pelo menos %d caracteres (use o que a central mostrou ao cadastrar o host)", minAgentTokenBytes)
	}
	allow, err := agent.ParseAllow(getenv("AGENT_ALLOW_CIDR"))
	if err != nil {
		return fmt.Errorf("AGENT_ALLOW_CIDR inválido (use IPs ou CIDRs separados por vírgula, no máximo 16, por exemplo 203.0.113.10,10.0.0.0/24): %w", err)
	}
	trusted, err := agent.ParseAllow(getenv("AGENT_TRUSTED_PROXIES"))
	if err != nil {
		return fmt.Errorf("AGENT_TRUSTED_PROXIES inválido (use IPs ou CIDRs separados por vírgula, no máximo 16): %w", err)
	}
	uid, err := strconv.Atoi(get("WORKSPACE_UID", "1000"))
	if err != nil || uid < 1 {
		return errors.New("WORKSPACE_UID deve ser um inteiro maior que zero")
	}
	upstream := strings.TrimSpace(getenv("AI_UPSTREAM"))
	dataDir := get("DATA_DIR", "/data")
	hostPath := strings.TrimSpace(getenv("DATA_HOST_PATH"))
	cl, err := docker.New(docker.Config{
		Host: get("DOCKER_HOST", "unix:///var/run/docker.sock"), DataDir: dataDir, HostPath: hostPath,
		HelperImage: get("WORKSPACE_IMAGE", config.DefaultWorkspaceImage), UID: uid, AIProxy: upstream != "",
	})
	if err != nil {
		return fmt.Errorf("configurar cliente Docker: %w", err)
	}
	defer cl.Close()
	if err := cl.Ping(ctx); err != nil {
		return fmt.Errorf("o Docker é obrigatório e não responde (ajuste DOCKER_HOST): %w", err)
	}
	if n, err := cl.MigrateLocalLayout(); err != nil {
		log.Warn("migração do layout local dos backups", "err", err)
	} else if n > 0 {
		log.Info("backups dos ambientes movidos para backups/workspaces", "pastas", n)
	}
	if hostPath == "" {
		hp, err := cl.DetectHostPath(ctx)
		if err != nil {
			return fmt.Errorf("descobrir onde /data está no host (defina DATA_HOST_PATH): %w", err)
		}
		log.Info("diretório de dados no host", "path", hp)
	}

	srv := &agent.Server{Rt: wshosts.Local{Client: cl}, Token: token, AgentVersion: agentVersion(), AIForward: upstream != "", Allow: allow, TrustedProxies: trusted, Log: log}
	if len(allow) == 0 {
		log.Warn("AGENT_ALLOW_CIDR não definido: o agente aceita pedidos de qualquer origem com o token certo; recomenda-se limitá-lo ao endereço da central")
	} else {
		log.Info("o agente só aceita as origens autorizadas", "n", len(allow))
	}
	servers := []*http.Server{{Addr: get("AGENT_LISTEN", ":8091"), Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second}}
	if upstream != "" {
		fwd, err := agent.AIForwarder(upstream)
		if err != nil {
			return err
		}
		servers = append(servers, &http.Server{Addr: get("AI_FORWARD_ADDR", ":8090"), Handler: fwd, ReadHeaderTimeout: 15 * time.Second})
	} else {
		log.Warn("AI_UPSTREAM não definido: os ambientes deste host ficam sem acesso à IA")
	}

	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func(s *http.Server) {
			log.Info("agente ouvindo", "addr", s.Addr)
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}(s)
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(shutdown)
	}
	return nil
}

// agentVersion identifica o binário (a revisão do Git quando disponível).
func agentVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return s.Value[:7]
			}
		}
	}
	if v := os.Getenv("AVERITOR_VERSION"); v != "" {
		return v
	}
	return "dev"
}
