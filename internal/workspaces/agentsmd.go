package workspaces

import (
	"strings"

	"github.com/craftero/craftero/internal/i18n"
)

// ComposeAgentsMD monta o AGENTS.md do ambiente: o texto da Receita e, no fim, o apêndice da plataforma no idioma do sistema.
// O apêndice vem por último e diz que vale sobre o resto, então a Receita não o desfaz.
func ComposeAgentsMD(recipeText, lang string) string {
	appendix := i18n.T(lang, "agents.appendix", map[string]string{"language": i18n.T(lang, "language.name", nil)})
	recipeText = strings.TrimRight(recipeText, "\n")
	if recipeText == "" {
		return appendix
	}
	return recipeText + "\n\n" + appendix
}
