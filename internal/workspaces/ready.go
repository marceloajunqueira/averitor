package workspaces

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
)

const (
	defaultReadyPath  = "/healthz" // o do code-server, quando o agente do app não é conhecido
	readyProbeTimeout = 800 * time.Millisecond
)

var bootStepName = regexp.MustCompile(`^[a-z_]{1,20}$`)

func (s *Service) readyPath(ctx context.Context, app *apps.App) string {
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return defaultReadyPath
	}
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return defaultReadyPath
	}
	if a, ok := recipes.Agent(cfg.Agent); ok && a.ReadyPath != "" {
		return a.ReadyPath
	}
	return defaultReadyPath
}

// AgentReady diz se a interface do agente já atende dentro do ambiente. Sem GateReady, o ambiente ligado já conta como pronto.
// O "sim" fica guardado até o ambiente ser ligado ou desligado de novo.
func (s *Service) AgentReady(ctx context.Context, app *apps.App) bool {
	if !s.GateReady {
		return true
	}
	s.readyMu.Lock()
	done := s.readyApps[app.ID]
	s.readyMu.Unlock()
	if done {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, readyProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.previewAddr(app.ID, recipes.EditorPort)+s.readyPath(ctx, app), nil)
	if err != nil {
		return false
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: s.transportOf(app.ID)}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return false
	}
	s.readyMu.Lock()
	if s.readyApps == nil {
		s.readyApps = map[string]bool{}
	}
	s.readyApps[app.ID] = true
	s.readyMu.Unlock()
	return true
}

func (s *Service) forgetReady(appID string) {
	s.readyMu.Lock()
	delete(s.readyApps, appID)
	s.readyMu.Unlock()
}

// Estados só de exibição de um ambiente cujo host não responde (spec 005); nunca são gravados.
const (
	StateUnavailable = "unavailable"
	StateLost        = "lost"
)

// DisplayState é o estado mostrado nas listas: um ambiente que subiu mas ainda não atende aparece como "ligando".
func (s *Service) DisplayState(ctx context.Context, app *apps.App, ws *apps.Workspace) string {
	if err := s.hostError(ctx, app.ID); err != nil { // o host do ambiente caiu: aparece como indisponível, nunca como parado
		var lost interface{ HostLost() bool }
		if errors.As(err, &lost) && lost.HostLost() {
			return StateLost
		}
		return StateUnavailable
	}
	if ws.State == apps.StateRunning && !s.AgentReady(ctx, app) {
		return apps.StateStarting
	}
	return ws.State
}

// parseBoot separa a etapa da ligação (boot.step) e o estado das dependências Python (deps.status).
func parseBoot(out string) (step, deps string) {
	a, b, _ := strings.Cut(out, "---")
	step, deps = strings.TrimSpace(a), strings.TrimSpace(b)
	if !bootStepName.MatchString(step) {
		step = ""
	}
	if deps != "installing" && deps != "failed" {
		deps = ""
	}
	return step, deps
}

// bootInfo lê o andamento que o entrypoint do ambiente grava; sem resposta do ambiente, volta vazio.
func (s *Service) bootInfo(ctx context.Context, appID string) (step, deps string) {
	const script = `cat "$HOME/.averitor/boot.step" 2>/dev/null; echo "---"; cat "$HOME/.averitor/deps.status" 2>/dev/null; true`
	out, err := s.Runtime.ExecOutput(ctx, appID, "", []string{"sh", "-c", script}, nil)
	if err != nil {
		return "", ""
	}
	return parseBoot(out)
}
