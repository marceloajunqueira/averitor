package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/recipes"
	defaultrecipe "github.com/averitor/averitor/internal/recipes/default"
)

type recipePreviewJSON struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	StartCommand string `json:"startCommand"`
	PreviewPort  int    `json:"previewPort"`
	EditorConfig struct {
		Agent string `json:"agent"`
	} `json:"editorConfig"`
}

func TestRecipePreviewPortAndAgentValidationViaAPI(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))

	list := decodeJSON[[]recipePreviewJSON](t, e.call("GET", "/api/v1/recipes", e.admin, nil))
	if len(list) != 1 || list[0].Name != defaultrecipe.Name || list[0].PreviewPort != 8501 || !strings.Contains(list[0].StartCommand, "{{preview.port}}") {
		t.Fatalf("a Receita padrão precisa vir com comando e porta: %+v", list)
	}

	base := func(extra map[string]any) map[string]any {
		b := map[string]any{"name": "Prévia " + t.Name(), "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "initialFiles": testInitialFiles}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	ok := e.call("POST", "/api/v1/recipes", e.admin, base(map[string]any{"startCommand": "serve --port={{preview.port}}", "previewPort": 3000}))
	if ok.Code != http.StatusCreated {
		t.Fatalf("receita com prévia = %d %s", ok.Code, ok.Body)
	}
	if got := decodeJSON[recipePreviewJSON](t, ok); got.PreviewPort != 3000 || got.StartCommand != "serve --port={{preview.port}}" {
		t.Fatalf("a prévia não voltou: %+v", got)
	}

	for name, extra := range map[string]map[string]any{
		"comando sem porta":      {"name": "A", "startCommand": "serve"},
		"porta do agente":        {"name": "B", "startCommand": "serve", "previewPort": 13337},
		"marcador desconhecido":  {"name": "C", "startCommand": "serve {{ai.apiKey}}", "previewPort": 3000},
		"comando com quebra":     {"name": "D", "startCommand": "a\nb", "previewPort": 3000},
		"agente inexistente":     {"name": "E", "editorConfig": map[string]any{"agent": "outro"}},
		"agente ainda bloqueado": {"name": "F", "editorConfig": map[string]any{"agent": "opencode"}},
	} {
		if rr := e.call("POST", "/api/v1/recipes", e.admin, base(extra)); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: esperava 400, veio %d %s", name, rr.Code, rr.Body)
		}
	}

	recipes.SetAgentReleased(recipes.AgentOpenCode, true)
	t.Cleanup(func() { recipes.SetAgentReleased(recipes.AgentOpenCode, false) })
	rr := e.call("POST", "/api/v1/recipes", e.admin, base(map[string]any{"name": "Conversa", "editorConfig": map[string]any{"agent": "opencode"}}))
	if rr.Code != http.StatusCreated {
		t.Fatalf("agente liberado = %d %s", rr.Code, rr.Body)
	}
	if got := decodeJSON[recipePreviewJSON](t, rr); got.EditorConfig.Agent != "opencode" {
		t.Fatalf("agente: %+v", got)
	}
}

func TestRecipePromptBlocksViaAPI(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))

	blocks := decodeJSON[struct {
		Profiles  []string `json:"profiles"`
		Workflows []string `json:"workflows"`
		Stacks    []struct {
			ID          string `json:"id"`
			PreviewPort int    `json:"previewPort"`
			Files       []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"stacks"`
	}](t, e.call("GET", "/api/v1/recipes/prompt-blocks", e.admin, nil))
	if len(blocks.Profiles) == 0 || len(blocks.Workflows) == 0 || len(blocks.Stacks) == 0 || blocks.Stacks[0].ID != "streamlit" {
		t.Fatalf("blocos: %+v", blocks)
	}
	hasCompose := false
	for _, f := range blocks.Stacks[0].Files {
		hasCompose = hasCompose || f.Path == "compose.yaml"
	}
	if !hasCompose {
		t.Fatalf("a stack precisa trazer o compose.yaml: %+v", blocks.Stacks[0].Files)
	}

	// só a stack: perfil, fluxo, arquivos, comando e porta vêm dos padrões
	body := map[string]any{"name": "Com stack", "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "stack": "streamlit"}
	rr := e.call("POST", "/api/v1/recipes", e.admin, body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("receita com stack = %d %s", rr.Code, rr.Body)
	}
	got := decodeJSON[struct {
		recipePreviewJSON
		Stack          string `json:"stack"`
		PromptProfile  string `json:"promptProfile"`
		PromptWorkflow string `json:"promptWorkflow"`
	}](t, rr)
	if got.Stack != "streamlit" || got.PromptProfile != "leigo" || got.PromptWorkflow != "publicar-direto" || got.PreviewPort != 8501 {
		t.Fatalf("padrões da stack: %+v", got)
	}

	if bad := e.call("POST", "/api/v1/recipes", e.admin, map[string]any{"name": "Ruim", "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "stack": "nao-existe"}); bad.Code != http.StatusBadRequest {
		t.Errorf("stack inexistente: esperava 400, veio %d %s", bad.Code, bad.Body)
	}

	pv := decodeJSON[struct {
		Prompt string `json:"prompt"`
	}](t, e.call("POST", "/api/v1/recipes/prompt-preview", e.admin, map[string]any{"stack": "streamlit", "agentsMd": "Regra extra."}))
	if !strings.Contains(pv.Prompt, "## Stack: Streamlit") || !strings.Contains(pv.Prompt, "Regra extra.") {
		t.Fatalf("prévia do prompt:\n%s", pv.Prompt)
	}
	legacy := decodeJSON[struct {
		Prompt string `json:"prompt"`
	}](t, e.call("POST", "/api/v1/recipes/prompt-preview", e.admin, map[string]any{"agentsMd": "só isto"}))
	if legacy.Prompt != "só isto" {
		t.Fatalf("sem blocos, a prévia é o texto da Receita: %q", legacy.Prompt)
	}
}

func TestRecipeOptionsAndVisualIdentityViaAPI(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))

	blocks := decodeJSON[struct {
		Options []struct {
			Name    string   `json:"name"`
			Values  []string `json:"values"`
			Default string   `json:"default"`
		} `json:"options"`
		Stacks []struct {
			ID           string `json:"id"`
			StartCommand string `json:"startCommand"`
		} `json:"stacks"`
	}](t, e.call("GET", "/api/v1/recipes/prompt-blocks", e.admin, nil))
	if len(blocks.Options) < 3 || blocks.Options[0].Name != "reuse" || blocks.Options[0].Default != "avaliar" || blocks.Options[0].Values[0] != "nenhum" {
		t.Fatalf("opções: %+v", blocks.Options)
	}
	if len(blocks.Stacks) < 2 || blocks.Stacks[0].ID != "streamlit" || blocks.Stacks[1].ID != "react" || blocks.Stacks[1].StartCommand == "" {
		t.Fatalf("stacks (a padrão vem primeiro): %+v", blocks.Stacks)
	}

	body := map[string]any{"name": "Avançada", "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "stack": "react",
		"promptOptions": map[string]string{"tests": "automatizados"}, "visualIdentity": true}
	rr := e.call("POST", "/api/v1/recipes", e.admin, body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("receita react = %d %s", rr.Code, rr.Body)
	}
	got := decodeJSON[struct {
		recipePreviewJSON
		PromptOptions  map[string]string `json:"promptOptions"`
		VisualIdentity bool              `json:"visualIdentity"`
	}](t, rr)
	if got.PreviewPort != 3000 || got.PromptOptions["tests"] != "automatizados" || got.PromptOptions["reuse"] != "avaliar" || !got.VisualIdentity {
		t.Fatalf("opções e identidade visual gravadas: %+v", got)
	}

	body["name"] = "Ruim"
	body["promptOptions"] = map[string]string{"tests": "nao-existe"}
	if bad := e.call("POST", "/api/v1/recipes", e.admin, body); bad.Code != http.StatusBadRequest {
		t.Errorf("opção inexistente: esperava 400, veio %d %s", bad.Code, bad.Body)
	}

	pv := decodeJSON[struct {
		Prompt string `json:"prompt"`
	}](t, e.call("POST", "/api/v1/recipes/prompt-preview", e.admin, map[string]any{"stack": "react", "promptOptions": map[string]string{"docs": "completa"}, "visualIdentity": true}))
	if !strings.Contains(pv.Prompt, "## Stack: React") || !strings.Contains(pv.Prompt, "## Documentação completa") {
		t.Fatalf("prévia do prompt:\n%s", pv.Prompt)
	}
}

func TestUserLanguagePreferenceViaAPI(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if me := e.call("GET", "/api/v1/me", e.user, nil); !strings.Contains(me.Body.String(), `"languageSet":false`) {
		t.Fatalf("sem preferência gravada: %s", me.Body)
	}
	if rr := e.call("PUT", "/api/v1/me/language", e.user, map[string]any{"language": "fr-FR"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("idioma não entregue = %d", rr.Code)
	}
	if rr := e.call("PUT", "/api/v1/me/language", e.user, map[string]any{"language": "en-US"}); rr.Code != http.StatusNoContent {
		t.Fatalf("salvar idioma = %d %s", rr.Code, rr.Body)
	}
	me := e.call("GET", "/api/v1/me", e.user, nil).Body.String()
	if !strings.Contains(me, `"language":"en-US"`) || !strings.Contains(me, `"languageSet":true`) {
		t.Fatalf("preferência da pessoa: %s", me)
	}
	if other := e.call("GET", "/api/v1/me", e.admin, nil).Body.String(); !strings.Contains(other, `"languageSet":false`) {
		t.Fatalf("a preferência é de cada pessoa: %s", other)
	}
}
