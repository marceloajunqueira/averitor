package recipes

import (
	"errors"
	"testing"
)

func TestParseEditorConfigDefaultsToZooAndValidates(t *testing.T) {
	c, err := ParseEditorConfig(`{}`)
	if err != nil || c.Agent != AgentZoo || len(c.Zoo) != 0 {
		t.Fatalf("padrão: %+v %v", c, err)
	}
	if c, err = ParseEditorConfig(`{"agent":"github-copilot","settings":{"editor.fontSize":16}}`); err != nil || c.Agent != AgentCopilot {
		t.Fatalf("copilot: %+v %v", c, err)
	}
	if c, err = ParseEditorConfig(`{"zoo":null}`); err != nil || len(c.Zoo) != 0 {
		t.Fatalf("zoo nulo: %+v %v", c, err)
	}
	if _, err = ParseEditorConfig(`{"zoo":{"globalSettings":{"language":"pt-BR"},"k":"{{ai.apiKey}} {{ ai.model }}"}}`); err != nil {
		t.Fatalf("placeholders válidos: %v", err)
	}
	for _, bad := range []string{`{"agent":"outro"}`, `{"zoo":[1]}`, `{"zoo":{"k":"{{ai.segredo}}"}}`, `[]`} {
		if _, err := ParseEditorConfig(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s deveria ser inválido: %v", bad, err)
		}
	}
}
