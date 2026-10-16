package workspaces

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
)

// AgentIncompatibleError bloqueia a abertura: a chave de IA do app não serve ao agente da Receita.
type AgentIncompatibleError struct{ Reason string }

func (e *AgentIncompatibleError) Error() string {
	return "a chave de IA não serve ao agente da Receita: " + e.Reason
}
func (e *AgentIncompatibleError) APIError() *apierr.Error {
	return apierr.New(http.StatusConflict, "agent.incompatible", map[string]any{"reason": e.Reason})
}

func agentIncompatible(reason string) error { return &AgentIncompatibleError{Reason: reason} }

// agentKey resolve a chave de IA do app a cada ligação; has é falso quando o app não tem chave (ou ela foi excluída).
func (s *Service) agentKey(ctx context.Context, orgID string, app *apps.App) (ai aikeys.AI, key string, has bool, err error) {
	if app.AIKeyID == "" || s.AIKeys == nil {
		return aikeys.AI{}, "", false, nil
	}
	ai, key, err = s.AIKeys.Resolve(ctx, orgID, app.AIKeyID)
	switch {
	case errors.Is(err, aikeys.ErrNotFound):
		return aikeys.AI{}, "", false, nil
	case err != nil:
		return aikeys.AI{}, "", false, err
	}
	return ai, key, true, nil
}

// checkAgent roda antes de ligar o ambiente de um agente de conversa: sem uma chave compatível, não liga e avisa o admin.
func (s *Service) checkAgent(ctx context.Context, orgID string, app *apps.App) error {
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return nil // sem versão (app em criação) vale o padrão: nada a conferir
	}
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return nil
	}
	spec, ok := recipes.Agent(cfg.Agent)
	if !ok || !spec.IsChat() {
		return nil
	}
	ai, _, has, err := s.agentKey(ctx, orgID, app)
	if err != nil {
		return err
	}
	reason, ok := CheckAgentKey(spec, &ai, has)
	if ok {
		return nil
	}
	if s.Alerts != nil {
		_ = s.Alerts.Create(ctx, alerts.Alert{
			OrgID: orgID, Kind: alerts.KindAgentIncompatible, AppID: app.ID, Severity: alerts.SeverityMedium,
			MessageKey: "alert.agent_incompatible", Params: map[string]any{"app": app.Name, "agent": spec.ID, "reason": reason},
		})
	}
	return agentIncompatible(reason)
}

// alertStartFailed avisa o admin quando o ambiente de um agente de conversa não ligou (prazo ou imagem não baixada).
func (s *Service) alertStartFailed(ctx context.Context, orgID string, app *apps.App, agent string) {
	if s.Alerts == nil {
		return
	}
	_ = s.Alerts.Create(ctx, alerts.Alert{
		OrgID: orgID, Kind: alerts.KindAgentStartFailed, AppID: app.ID, Severity: alerts.SeverityMedium,
		MessageKey: "alert.agent_start_failed", Params: map[string]any{"app": app.Name, "agent": agent},
	})
}
