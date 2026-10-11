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
