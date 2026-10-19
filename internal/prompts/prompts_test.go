package prompts

import (
	"errors"
	"strings"
	"testing"
)

func TestComposeOrderAndSubstitution(t *testing.T) {
	out, err := Compose(Selection{Stack: "streamlit"}, "Regra da empresa.", Context{AppName: "vendas"})
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"# AGENTS.md", "## Perfil: pessoa leiga", "## Fluxo: publicar direto", "## Stack: Streamlit", "## Instruções desta Receita", "Regra da empresa.", "## Este app"}
	last := -1
	for _, want := range order {
		i := strings.Index(out, want)
		if i < 0 || i < last {
			t.Fatalf("%q fora de ordem ou ausente (pos %d, anterior %d):\n%s", want, i, last, out)
		}
		last = i
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("sobrou marcador sem trocar:\n%s", out)
	}
	if !strings.Contains(out, "--server.port=8501") || !strings.Contains(out, "~/vendas") {
		t.Fatalf("marcadores não foram trocados:\n%s", out)
	}
}

func TestComposeLeavesRecipeTextUntouchedAndSkipsEmptySections(t *testing.T) {
	out, err := Compose(Selection{Profile: "avancado"}, "Use {{preview.port}} literal.", Context{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Use {{preview.port}} literal.") {
		t.Fatal("o texto da Receita não pode ter marcadores trocados")
	}
	if strings.Contains(out, "## Stack") || strings.Contains(out, "## Este app") || strings.Contains(out, "## Perfil: pessoa leiga") {
		t.Fatalf("seções que não foram escolhidas apareceram:\n%s", out)
	}
	out, _ = Compose(Selection{Profile: "avancado"}, "  \n", Context{})
	if strings.Contains(out, "Instruções desta Receita") {
		t.Fatal("texto vazio da Receita não gera seção")
	}
}

func TestSelectionDefaultsAndValidate(t *testing.T) {
	if got := (Selection{}).WithDefaults(); !got.IsZero() {
		t.Fatalf("sem escolha nada é completado: %+v", got)
	}
	if got := (Selection{Stack: "streamlit"}).WithDefaults(); got.Profile != DefaultProfile || got.Workflow != DefaultWorkflow {
		t.Fatalf("padrões: %+v", got)
	}
	if err := Validate(Selection{}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(Selection{Stack: "streamlit"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Selection{{Stack: "nao-existe"}, {Profile: "x"}, {Workflow: "../core"}, {Stack: "../blocks"}} {
		if err := Validate(bad); !errors.Is(err, ErrUnknown) {
			t.Errorf("%+v: esperava ErrUnknown, veio %v", bad, err)
		}
	}
}

func TestStackCarriesFilesAndPreview(t *testing.T) {
	st, err := StackByID("streamlit")
	if err != nil {
		t.Fatal(err)
	}
	if st.PreviewPort != 8501 || !strings.Contains(st.StartCommand, "{{preview.port}}") {
		t.Fatalf("prévia da stack: %+v", st)
	}
	got := map[string]bool{}
	for _, f := range st.Files {
		got[f.Path] = true
	}
	for _, want := range []string{"Dockerfile", "app.py", "compose.yaml", "requirements.txt"} {
		if !got[want] {
			t.Errorf("arquivo %s ausente", want)
		}
	}
	if got["AGENTS.md"] {
		t.Error("AGENTS.md nunca vem da stack")
	}
}

func TestListsIncludeShippedBlocks(t *testing.T) {
	has := func(list []string, id string) bool {
		for _, v := range list {
			if v == id {
				return true
			}
		}
		return false
	}
	if !has(Profiles(), "leigo") || !has(Profiles(), "avancado") || !has(Workflows(), "publicar-direto") || !has(Stacks(), "streamlit") {
		t.Fatalf("blocos: %v %v %v", Profiles(), Workflows(), Stacks())
	}
}

func TestComposeUsesLanguageAndButtonNames(t *testing.T) {
	out, err := Compose(Selection{Stack: "react"}, "", Context{Language: "English", Buttons: Buttons{Preview: "Preview", Publish: "Publish changes", Variables: "Variables"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Responda sempre em English") || !strings.Contains(out, "**Preview**") || strings.Contains(out, "Pré-visualizar") {
		t.Fatalf("idioma e botões:\n%s", out)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("sobrou marcador sem trocar:\n%s", out)
	}
	out, _ = Compose(Selection{Stack: "streamlit"}, "", Context{})
	if !strings.Contains(out, "Responda sempre em português do Brasil") || !strings.Contains(out, "**Pré-visualizar**") {
		t.Fatalf("padrões em português:\n%s", out)
	}
}

func TestComposeOptionsAndNone(t *testing.T) {
	out, err := Compose(Selection{Stack: "streamlit"}, "", Context{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "## Reuso de código") || strings.Contains(out, "## Testes automatizados") || strings.Contains(out, "## Documentação completa") {
		t.Fatalf("só o reuso vem por padrão:\n%s", out)
	}
	if !strings.Contains(out, "## README.md") {
		t.Fatalf("o README é sempre obrigatório:\n%s", out)
	}
	out, err = Compose(Selection{Stack: "streamlit", Options: map[string]string{"reuse": OptionNone, "tests": "automatizados", "autonomy": "confirmar", "docs": "completa"}}, "", Context{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "## Reuso de código") || !strings.Contains(out, "## Testes automatizados") || !strings.Contains(out, "## Autonomia") || !strings.Contains(out, "## Documentação completa") || !strings.Contains(out, "`docs/`") || !strings.Contains(out, "integracoes.md") || !strings.Contains(out, "manual-de-uso.md") || !strings.Contains(out, "requisitos.md") {
		t.Fatalf("opções escolhidas:\n%s", out)
	}
	for _, o := range Options() {
		if o.Values[0] != OptionNone || len(o.Values) < 1 {
			t.Errorf("opção %s sem OptionNone primeiro: %v", o.Name, o.Values)
		}
		if err := Validate(Selection{Options: map[string]string{o.Name: o.Default}}); err != nil {
			t.Errorf("padrão de %s inválido: %v", o.Name, err)
		}
	}
}

func TestVisualIdentityBlockAndBrandFiles(t *testing.T) {
	brand := Brand{Color: "#112233", Logo: []byte("png"), LogoExt: "png"}
	out, err := Compose(Selection{Stack: "react", VisualIdentity: true}, "", Context{Brand: &brand})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "## Identidade visual da empresa") || !strings.Contains(out, "#112233") || !strings.Contains(out, "`public/brand/logo.png`") {
		t.Fatalf("identidade visual:\n%s", out)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("sobrou marcador sem trocar:\n%s", out)
	}
	out, _ = Compose(Selection{Stack: "react"}, "", Context{Brand: &brand})
	if strings.Contains(out, "Identidade visual") {
		t.Fatal("sem a opção marcada a seção não aparece")
	}
	out, _ = Compose(Selection{Stack: "react", VisualIdentity: true}, "", Context{Brand: &Brand{}})
	if !strings.Contains(out, DefaultBrandColor) || strings.Contains(out, "**Logotipo:**") {
		t.Fatalf("sem cor nem logotipo:\n%s", out)
	}

	st, err := StackByID("react")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range st.WithBrand(brand) {
		got[f.Path] = f.Content
	}
	if got["public/brand/logo.png"] != "png" || !strings.Contains(got["src/styles.css"], "--brand: #112233;") || !strings.Contains(got["src/App.tsx"], `brand/logo.png`) {
		t.Fatalf("arquivos com a marca: %v", got)
	}
	if got["package.json"] == "" || strings.Contains(got["index.html"], "{{") {
		t.Fatalf("o restante do modelo continua e nenhum marcador sobra: %v", got["index.html"])
	}
	sl, _ := StackByID("streamlit")
	files := map[string]string{}
	for _, f := range sl.WithBrand(brand) {
		files[f.Path] = f.Content
	}
	if !strings.Contains(files[".streamlit/config.toml"], `primaryColor = "#112233"`) || files["brand/logo.png"] != "png" {
		t.Fatalf("streamlit com a marca: %v", files)
	}
	if len(sl.WithBrand(Brand{})) != len(sl.Files)+1 { // só o config.toml entra; app.py troca o original
		t.Fatalf("sem logotipo nenhum arquivo de logotipo: %d", len(sl.WithBrand(Brand{})))
	}
}

func TestReactStackIsComplete(t *testing.T) {
	st, err := StackByID("react")
	if err != nil {
		t.Fatal(err)
	}
	if st.PreviewPort != 3000 || !strings.Contains(st.StartCommand, "{{preview.port}}") || st.LogoDir == "" {
		t.Fatalf("stack react: %+v", st)
	}
	got := map[string]bool{}
	for _, f := range st.Files {
		got[f.Path] = true
	}
	for _, want := range []string{"Dockerfile", "compose.yaml", "package.json", "index.html", "vite.config.ts", "src/App.tsx", "server/index.js", ".gitignore"} {
		if !got[want] {
			t.Errorf("arquivo %s ausente", want)
		}
	}
}

// As stacks e o bloco central orientam testes com cenários reais no Chromium que já vem na imagem.
func TestStacksAndCoreGuideRealScenarioTests(t *testing.T) {
	for _, id := range Stacks() {
		out, err := Compose(Selection{Stack: id}, "", Context{AppName: "vendas"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "**Testes**") || !strings.Contains(strings.ToLower(out), "playwright") || !strings.Contains(out, "chrome") {
			t.Errorf("a stack %s precisa orientar testes no navegador (Playwright com o canal chrome):\n%s", id, out)
		}
		if !strings.Contains(out, "Chromium") {
			t.Errorf("a stack %s: o bloco central precisa citar o Chromium já instalado", id)
		}
	}
}
