package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/craftero/craftero/internal/recipes"
	defaultrecipe "github.com/craftero/craftero/internal/recipes/default"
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
