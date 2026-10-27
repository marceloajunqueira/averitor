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
		for _, must := range []string{"~/.averitor/last-save.txt", "~/.averitor/last-publication-error.txt", "~/.averitor/agent-notice.txt", "/run/averitor/", "origin/main"} {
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
	if !strings.HasPrefix(out, "## Testes com cenários reais") || !strings.Contains(out, "## Instruções adicionais da plataforma") {
		t.Errorf("sem texto da Receita e idioma desconhecido cai em pt-BR: %q", out[:30])
	}
}

// A regra de testes vai em todo AGENTS.md, de qualquer agente, depois do texto da Receita e antes do apêndice.
func TestTestRulesAreInEveryAgentsMDAfterTheRecipeText(t *testing.T) {
	for lang, title := range map[string]string{"pt-BR": "## Testes com cenários reais (sempre)", "en-US": "## Tests with real scenarios (always)"} {
		code := WithTestRules("# Receita livre\nSem o núcleo da plataforma.\n", lang)
		if !strings.HasPrefix(code, "# Receita livre") || strings.Index(code, title) < strings.Index(code, "Sem o núcleo") || !strings.Contains(code, "Chromium") {
			t.Errorf("%s (Zoo Code e Copilot): %q", lang, code)
		}
		if strings.Contains(code, "Instruções adicionais da plataforma") || strings.Contains(code, "Additional platform instructions") {
			t.Errorf("%s: o apêndice é só dos agentes de conversa", lang)
		}
		res := map[string]string{"pt-BR": "## Memória e disco", "en-US": "## Memory and disk"}[lang]
		if strings.Index(code, res) < strings.Index(code, title) {
			t.Errorf("%s: a regra de memória e disco vem depois da de testes: %q", lang, code)
		}
		chat := ComposeAgentsMD("# Receita livre\n", lang)
		if strings.Count(chat, res) != 1 || strings.Index(chat, res) > strings.Index(chat, "last-save.txt") {
			t.Errorf("%s (conversa): a regra de memória e disco vem uma vez, antes do apêndice", lang)
		}
		if strings.Count(chat, title) != 1 || strings.Index(chat, title) > strings.Index(chat, "last-save.txt") {
			t.Errorf("%s (conversa): a regra de testes vem uma vez, antes do apêndice", lang)
		}
	}
}
