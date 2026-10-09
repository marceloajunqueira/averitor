package recipes

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Agentes de código dos ambientes com code-server (os de conversa estão em agents.go).
const (
	AgentZoo     = "zoo-code"
	AgentCopilot = "github-copilot"
)

// ZooPlaceholders são os valores da chave de IA do app que o modelo do Zoo Code pode referenciar como {{nome}}.
var ZooPlaceholders = []string{
	"ai.apiKey", "ai.baseUrl", "ai.model", "ai.contextWindow", "ai.supportsImages", "ai.isAzure",
	"ai.inputPrice", "ai.outputPrice", "ai.cacheReadsPrice", "ai.cacheWritesPrice", "ai.supportsPromptCache",
}

var placeholderRe = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// EditorConfig é o campo editor_config da versão: ajustes do code-server, o agente de código e, opcionalmente,
// o modelo completo (JSON) do arquivo de importação do Zoo Code.
type EditorConfig struct {
	Settings map[string]any  `json:"settings,omitempty"`
	Agent    string          `json:"agent,omitempty"`
	Zoo      json.RawMessage `json:"zoo,omitempty"`
}

// ParseEditorConfig lê e valida o campo; o agente padrão é o Zoo Code.
func ParseEditorConfig(raw string) (EditorConfig, error) {
	var c EditorConfig
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return c, fmt.Errorf("%w: editor", ErrInvalid)
		}
	}
	if c.Agent == "" {
		c.Agent = AgentZoo
	}
	if _, ok := Agent(c.Agent); !ok {
		return c, fmt.Errorf("%w: agente de código", ErrInvalid)
	}
	if c.Agent != AgentZoo {
		c.Zoo = nil // o modelo do Zoo Code só vale para o zoo-code
	}
	if string(c.Zoo) == "null" {
		c.Zoo = nil
	}
	if len(c.Zoo) > 0 {
		if err := validateZooTemplate(c.Zoo); err != nil {
			return c, err
		}
	}
	return c, nil
}

// validateZooTemplate exige um objeto JSON e só aceita os placeholders conhecidos.
func validateZooTemplate(raw json.RawMessage) error {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: o JSON do Zoo Code precisa ser um objeto", ErrInvalid)
	}
	var bad string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for _, m := range placeholderRe.FindAllStringSubmatch(x, -1) {
				if !knownPlaceholder(strings.TrimSpace(m[1])) && bad == "" {
					bad = strings.TrimSpace(m[1])
				}
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(doc)
	if bad != "" {
		return fmt.Errorf("%w: placeholder desconhecido no JSON do Zoo Code: {{%s}}", ErrInvalid, bad)
	}
	return nil
}

func knownPlaceholder(name string) bool {
	for _, p := range ZooPlaceholders {
		if p == name {
			return true
		}
	}
	return false
}

// PlaceholderName devolve o nome se s for exatamente um placeholder ({{nome}}).
func PlaceholderName(s string) (string, bool) {
	m := placeholderRe.FindStringSubmatch(s)
	if m == nil || m[0] != strings.TrimSpace(s) {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

// ReplacePlaceholders troca cada {{nome}} dentro do texto pelo valor devolvido por value.
func ReplacePlaceholders(s string, value func(name string) any) string {
	return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		return fmt.Sprint(value(strings.TrimSpace(m[2 : len(m)-2])))
	})
}
