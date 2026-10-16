// Package appenv gerencia as variáveis de ambiente e os segredos de cada app: valores selados no Averitor (fonte de
// verdade), variáveis declaradas no compose.yaml do repositório e aplicação no destino de publicação (spec 002).
package appenv

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// NamePattern é a regra de nome de variável (data-model.md): letra ou sublinhado e depois até 127 letras, números ou sublinhado.
var NamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// Declared é uma variável que o compose.yaml do repositório usa.
type Declared struct {
	Name     string
	Required bool // ${NOME:?mensagem}
	Secret   bool // inferido pelo nome
}

var (
	braced = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?+])[^}]*)?\}`)
	bare   = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)
	secret = regexp.MustCompile(`(?i)(KEY|SECRET|TOKEN|PASSWORD|PASSWD|PASS|PRIVATE|CREDENTIAL)`)
)

// InferSecret diz se o nome parece de uma credencial (o admin pode trocar depois).
func InferSecret(name string) bool { return secret.MatchString(name) }

// reserved são variáveis que o destino de publicação ou o shell fornecem; não são do app.
func reserved(name string) bool {
	return strings.HasPrefix(name, "SERVICE_") || strings.HasPrefix(name, "COOLIFY_") ||
		name == "HOME" || name == "PATH" || name == "PWD" || name == "USER"
}

// ParseCompose lê as variáveis que o compose.yaml usa: referências ${NOME}, ${NOME:-padrão}, ${NOME:?mensagem} e itens
// de "environment" sem valor. Variáveis com padrão (:-) continuam declaradas, mas não obrigatórias.
func ParseCompose(raw []byte) ([]Declared, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("compose.yaml inválido: %w", err)
	}
	found := map[string]*Declared{}
	add := func(name string, required bool) {
		if !NamePattern.MatchString(name) || reserved(name) {
			return
		}
		d, ok := found[name]
		if !ok {
			d = &Declared{Name: name, Secret: InferSecret(name)}
			found[name] = d
		}
		d.Required = d.Required || required
	}
	var walk func(n *yaml.Node, inEnv bool)
	walk = func(n *yaml.Node, inEnv bool) {
		switch n.Kind {
		case yaml.DocumentNode, yaml.AliasNode:
			for _, c := range n.Content {
				walk(c, inEnv)
			}
		case yaml.ScalarNode:
			text := strings.ReplaceAll(n.Value, "$$", "")
			for _, m := range braced.FindAllStringSubmatch(text, -1) {
				add(m[1], strings.Contains(m[2], "?"))
			}
			text = braced.ReplaceAllString(text, "")
			for _, m := range bare.FindAllStringSubmatch(text, -1) {
				add(m[1], false)
			}
		case yaml.SequenceNode:
			for _, c := range n.Content {
				if inEnv && c.Kind == yaml.ScalarNode && !strings.ContainsAny(c.Value, "=$") {
					add(strings.TrimSpace(c.Value), false) // "- NOME" sem valor
				}
				walk(c, inEnv)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				if inEnv && v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
					add(k.Value, false) // "NOME:" sem valor
				}
				walk(v, inEnv || k.Value == "environment")
			}
		}
	}
	walk(&doc, false)
	out := make([]Declared, 0, len(found))
	for _, d := range found {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
