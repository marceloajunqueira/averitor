package workspaces

import (
	"strings"
	"testing"
)

func TestComposeAgentsMDPutsPlatformAppendixLastInBothLanguages(t *testing.T) {
	for lang, want := range map[string]string{
		"pt-BR": "responda sempre em português do Brasil",
		"en-US": "always reply in English",
	} {
		out := ComposeAgentsMD("# Regras da Receita\nUse Streamlit.\n", lang)
		if !strings.HasPrefix(out, "# Regras da Receita\nUse Streamlit.") {
			t.Errorf("%s: o texto da Receita vem primeiro: %q", lang, out[:40])
		}
		idx := strings.Index(out, want)
		if idx < 0 || idx < strings.Index(out, "Use Streamlit.") {
			t.Errorf("%s: apêndice ausente ou antes do texto da Receita", lang)
		}
		for _, must := range []string{"~/.craftero/last-save.txt", "~/.craftero/last-publication-error.txt", "~/.craftero/agent-notice.txt", "/run/craftero/", "origin/main"} {
			if !strings.Contains(out, must) {
				t.Errorf("%s: falta %s", lang, must)
			}
		}
		if strings.Contains(out, "{language}") {
			t.Errorf("%s: parâmetro sem trocar", lang)
		}
	}
}

func TestComposeAgentsMDWithEmptyRecipeAndUnknownLanguage(t *testing.T) {
	out := ComposeAgentsMD("", "fr-FR")
	if !strings.HasPrefix(out, "## Instruções adicionais da plataforma") {
		t.Errorf("sem texto da Receita e idioma desconhecido cai em pt-BR: %q", out[:30])
	}
}
