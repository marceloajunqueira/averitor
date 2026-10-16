package workspaces

import (
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
)

func TestCheckAgentKey(t *testing.T) {
	chat := recipes.AgentSpec{ID: "x", Kind: recipes.KindChat, KeyKinds: []string{recipes.KeyOpenAI}, MinContext: 32000}
	openai := &aikeys.AI{BaseURL: "https://llm.acme.com/v1", ContextWindow: 128000}
	for _, tc := range []struct {
		name   string
		agent  recipes.AgentSpec
		key    *aikeys.AI
		has    bool
		reason string
	}{
		{"sem chave", chat, nil, false, ReasonKeyMissing},
		{"azure não aceito", chat, &aikeys.AI{BaseURL: "https://x.openai.azure.com"}, true, ReasonKeyUnsupported},
		{"foundry não aceito", chat, &aikeys.AI{BaseURL: "https://x.services.ai.azure.com"}, true, ReasonKeyUnsupported},
		{"contexto pequeno", chat, &aikeys.AI{BaseURL: "https://llm.acme.com/v1", ContextWindow: 8000}, true, ReasonContextSmall},
		{"contexto desconhecido vale", chat, &aikeys.AI{BaseURL: "https://llm.acme.com/v1"}, true, ""},
		{"serve", chat, openai, true, ""},
	} {
		got, ok := CheckAgentKey(tc.agent, tc.key, tc.has)
		if got != tc.reason || ok != (tc.reason == "") {
			t.Errorf("%s: %q %v", tc.name, got, ok)
		}
	}
	for _, id := range []string{recipes.AgentZoo, recipes.AgentCopilot} {
		a, _ := recipes.Agent(id)
		if r, ok := CheckAgentKey(a, nil, false); !ok || r != "" {
			t.Errorf("%s sem chave segue como hoje: %q %v", id, r, ok)
		}
	}
}
