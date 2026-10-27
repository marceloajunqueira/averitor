package workspaces

import (
	"strconv"
	"strings"

	"github.com/averitor/averitor/internal/i18n"
)

// ResourceLimits são os limites efetivos do ambiente (Receita com o override do app), que a IA precisa saber para não estourá-los.
type ResourceLimits struct {
	MemoryMB int
	CPUs     float64
	DiskMB   int
}

// WithTestRules acrescenta ao AGENTS.md a regra de testes com cenários reais e a de cuidado com memória e disco. Vale para toda Receita e para todo agente (inclusive
// Receitas de texto livre, que não têm o núcleo da plataforma) e vem depois do texto da Receita, dizendo que vale sobre o resto.
func WithTestRules(recipeText, lang string, limits ...ResourceLimits) string {
	rules := i18n.T(lang, "agents.tests", nil) + "\n" + i18n.T(lang, "agents.resources", nil)
	if len(limits) > 0 && limits[0].MemoryMB > 0 {
		l := limits[0]
		rules = strings.TrimRight(rules, "\n") + "\n" + i18n.T(lang, "agents.limits", map[string]string{
			"memory": strconv.Itoa(l.MemoryMB), "cpus": strconv.FormatFloat(l.CPUs, 'f', -1, 64), "disk": strconv.Itoa(l.DiskMB),
		})
	}
	recipeText = strings.TrimRight(recipeText, "\n")
	if recipeText == "" {
		return rules
	}
	return recipeText + "\n\n" + rules
}

// ComposeAgentsMD monta o AGENTS.md dos agentes de conversa: o texto da Receita, a regra de testes e, no fim, o apêndice da
// plataforma no idioma do sistema. O apêndice vem por último e diz que vale sobre o resto, então a Receita não o desfaz.
func ComposeAgentsMD(recipeText, lang string, limits ...ResourceLimits) string {
	appendix := i18n.T(lang, "agents.appendix", map[string]string{"language": i18n.T(lang, "language.name", nil)})
	return strings.TrimRight(WithTestRules(recipeText, lang, limits...), "\n") + "\n\n" + appendix
}
