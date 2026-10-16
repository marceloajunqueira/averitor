package recipes

import (
	"errors"
	"testing"
)

func TestAgentRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Agents() {
		if a.ID == "" || seen[a.ID] {
			t.Fatalf("id vazio ou repetido: %q", a.ID)
		}
		seen[a.ID] = true
		if a.Kind != KindIDE && a.Kind != KindChat {
			t.Errorf("%s: tipo de interface %q", a.ID, a.Kind)
		}
		if a.ReadyPath == "" || a.DescriptionKey == "" {
			t.Errorf("%s: falta caminho de prontidão ou descrição", a.ID)
		}
	}
	for _, id := range []string{AgentZoo, AgentCopilot, AgentOpenCode, AgentOpenHands} {
		if _, ok := Agent(id); !ok {
			t.Errorf("agente %s ausente do registro", id)
		}
	}
	if _, ok := Agent("outro"); ok {
		t.Error("agente desconhecido não pode existir")
	}
	zoo, _ := Agent(AgentZoo)
	if zoo.IsChat() || zoo.ReadyPath != "/healthz" || !zoo.Released || !zoo.AcceptsKey(KeyAzure) {
		t.Errorf("zoo-code mudou: %+v", zoo)
	}
	if cp, _ := Agent(AgentCopilot); cp.IsChat() || !cp.Released || cp.AcceptsKey(KeyOpenAI) {
		t.Errorf("github-copilot mudou: %+v", cp)
	}
	oc, _ := Agent(AgentOpenCode)
	oh, _ := Agent(AgentOpenHands)
	if !oc.IsChat() || !oh.IsChat() || oc.ImageSuffix != "-opencode" || oh.ImageSuffix != "-openhands" {
		t.Errorf("agentes de conversa: %+v %+v", oc, oh)
	}
	if oc.Released || oh.Released {
		t.Error("os agentes de conversa só são liberados depois dos portões técnicos")
	}
}

func TestSetAgentReleased(t *testing.T) {
	t.Cleanup(func() { SetAgentReleased(AgentOpenCode, false) })
	if agentReleased(AgentOpenCode) {
		t.Fatal("opencode começa não liberado")
	}
	SetAgentReleased(AgentOpenCode, true)
	if !agentReleased(AgentOpenCode) || agentReleased("outro") {
		t.Fatal("liberação não aplicada")
	}
}

func TestParseEditorConfigWithNewAgents(t *testing.T) {
	for _, id := range []string{AgentOpenCode, AgentOpenHands} {
		c, err := ParseEditorConfig(`{"agent":"` + id + `","zoo":{"k":"v"}}`)
		if err != nil || c.Agent != id {
			t.Fatalf("%s: %+v %v", id, c, err)
		}
		if len(c.Zoo) != 0 {
			t.Errorf("%s: o modelo do Zoo Code só vale para o zoo-code", id)
		}
	}
	if _, err := ParseEditorConfig(`{"agent":"zoo-code","zoo":[1]}`); !errors.Is(err, ErrInvalid) {
		t.Errorf("zoo inválido no zoo-code deve falhar: %v", err)
	}
}

func TestVersionImageForFollowsTheAgentUnlessTheRecipeSetsOne(t *testing.T) {
	base := "ghcr.io/x/ws:latest"
	ide := &Version{EditorConfig: `{"agent":"github-copilot"}`}
	oc := &Version{EditorConfig: `{"agent":"opencode"}`}
	oh := &Version{EditorConfig: `{"agent":"openhands"}`}
	custom := &Version{EditorConfig: `{"agent":"opencode"}`, Image: "meu/imagem:1"}
	if got := ide.ImageFor(base, nil); got != base {
		t.Errorf("code-server usa a padrão: %q", got)
	}
	if got := (&Version{}).ImageFor(base, nil); got != base {
		t.Errorf("sem editor_config vale o zoo-code: %q", got)
	}
	if got := oc.ImageFor(base, nil); got != "ghcr.io/x/ws-opencode:latest" {
		t.Errorf("opencode: %q", got)
	}
	if got := oh.ImageFor(base, nil); got != "ghcr.io/x/ws-openhands:latest" {
		t.Errorf("openhands: %q", got)
	}
	if got := custom.ImageFor(base, nil); got != "meu/imagem:1" {
		t.Errorf("a imagem da Receita vale: %q", got)
	}
	override := func(suffix string) string { return "reg/" + suffix + ":v" }
	if got := oc.ImageFor(base, override); got != "reg/-opencode:v" {
		t.Errorf("a resolução da instalação vence a derivação: %q", got)
	}
	if got := oc.ImageFor("", nil); got != "ghcr.io/marceloajunqueira/averitor-workspace-opencode:latest" {
		t.Errorf("sem base vale o padrão embutido: %q", got)
	}
}
