package workspaces

import (
	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
)

// Motivos de incompatibilidade entre o agente da Receita e a chave de IA do app.
const (
	ReasonKeyMissing     = "key_missing"
	ReasonKeyUnsupported = "key_unsupported"
	ReasonContextSmall   = "context_small"
)

// CheckAgentKey diz se a chave de IA do app serve ao agente. Os agentes de conversa exigem chave; os que abrem o
// code-server seguem as regras de antes (sem chave, o ambiente abre sem IA). O suporte do modelo a ferramentas não é detectável.
func CheckAgentKey(agent recipes.AgentSpec, key *aikeys.AI, hasKey bool) (reason string, ok bool) {
	if !agent.IsChat() {
		return "", true
	}
	if !hasKey || key == nil {
		return ReasonKeyMissing, false
	}
	if !agent.AcceptsKey(aikeys.Kind(key.BaseURL)) {
		return ReasonKeyUnsupported, false
	}
	if key.ContextWindow > 0 && key.ContextWindow < agent.MinContext {
		return ReasonContextSmall, false
	}
	return "", true
}
