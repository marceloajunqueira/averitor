package i18n

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

var paramRe = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestCatalogsHaveTheSameKeysAndPlaceholders(t *testing.T) {
	base := catalogs[PTBR]
	for _, lang := range Languages() {
		c := catalogs[lang]
		if strings.Join(keys(c), ",") != strings.Join(keys(base), ",") {
			t.Fatalf("%s tem chaves diferentes de pt-BR: %v x %v", lang, keys(c), keys(base))
		}
		for k, v := range c {
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s/%s vazio", lang, k)
			}
			got := paramRe.FindAllString(v, -1)
			want := paramRe.FindAllString(base[k], -1)
			sort.Strings(got)
			sort.Strings(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("%s/%s usa parâmetros diferentes de pt-BR: %v x %v", lang, k, got, want)
			}
		}
	}
}

func TestTranslatesFallsBackAndReplacesParams(t *testing.T) {
	if got := T(PTBR, "commit.message", nil); got != "Alterações feitas no Averitor" {
		t.Fatalf("pt-BR: %q", got)
	}
	if got := T(ENUS, "commit.message", nil); got != "Changes made in Averitor" {
		t.Fatalf("en-US: %q", got)
	}
	if got := T("fr-FR", "commit.message", nil); got != "Alterações feitas no Averitor" {
		t.Fatalf("idioma desconhecido cai para pt-BR: %q", got)
	}
	if got := T(PTBR, "nao.existe", nil); got != "nao.existe" {
		t.Fatalf("chave ausente devolve a chave: %q", got)
	}
	app := T(ENUS, "agents.appendix", map[string]string{"language": T(ENUS, "language.name", nil)})
	if !strings.Contains(app, "always reply in English") || strings.Contains(app, "{language}") {
		t.Fatalf("apêndice em inglês: %q", app)
	}
	app = T(PTBR, "agents.appendix", map[string]string{"language": T(PTBR, "language.name", nil)})
	if !strings.Contains(app, "responda sempre em português do Brasil") {
		t.Fatalf("apêndice em português: %q", app)
	}
}

func TestAppendixMentionsTheFilesTheAgentMustCheck(t *testing.T) {
	for _, lang := range Languages() {
		a := T(lang, "agents.appendix", nil)
		for _, want := range []string{"~/.averitor/last-save.txt", "~/.averitor/last-publication-error.txt", "~/.averitor/agent-notice.txt", "/run/averitor/", "origin/main"} {
			if !strings.Contains(a, want) {
				t.Errorf("%s: o apêndice precisa citar %s", lang, want)
			}
		}
	}
}

// A regra de testes com cenários reais vai em todo AGENTS.md (chave agents.tests), com o Chromium da imagem.
func TestTestRulesRequireRealScenarioTests(t *testing.T) {
	for _, lang := range Languages() {
		a := T(lang, "agents.tests", nil)
		for _, want := range []string{"Chromium", "Playwright", "/usr/bin/chromedriver", "tests/", "README.md", "MEMORY.md", "playwright install"} {
			if !strings.Contains(a, want) {
				t.Errorf("%s: a regra de testes precisa citar %s", lang, want)
			}
		}
	}
	if !strings.HasPrefix(T(PTBR, "agents.tests", nil), "## Testes com cenários reais (sempre)") || !strings.HasPrefix(T(ENUS, "agents.tests", nil), "## Tests with real scenarios (always)") {
		t.Error("o título da regra de testes mudou")
	}
}

// A regra de memória e disco também vai em todo AGENTS.md (chave agents.resources).
func TestResourceRulesAskForCareWithMemoryAndDisk(t *testing.T) {
	for _, lang := range Languages() {
		a := T(lang, "agents.resources", nil)
		for _, want := range []string{"--workers=1", "node_modules", "free -m", "du -sh", ".gitignore", "137"} {
			if !strings.Contains(a, want) {
				t.Errorf("%s: a regra de memória e disco precisa citar %s", lang, want)
			}
		}
	}
	if !strings.HasPrefix(T(PTBR, "agents.resources", nil), "## Memória e disco") || !strings.HasPrefix(T(ENUS, "agents.resources", nil), "## Memory and disk") {
		t.Error("o título da regra de memória e disco mudou")
	}
}

func TestValid(t *testing.T) {
	if !Valid("pt-BR") || !Valid("en-US") || Valid("es") || Valid("") {
		t.Fatal("idiomas válidos errados")
	}
}
