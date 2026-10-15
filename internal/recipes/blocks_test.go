package recipes

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestApplyBlocksFillsDefaultsAndStackData(t *testing.T) {
	spec, err := applyBlocks(VersionSpec{Stack: "streamlit"})
	if err != nil {
		t.Fatal(err)
	}
	if spec.PromptProfile != "leigo" || spec.PromptWorkflow != "publicar-direto" {
		t.Fatalf("perfil e fluxo padrão: %+v", spec)
	}
	if spec.PreviewPort != 8501 || !strings.Contains(spec.StartCommand, "{{preview.port}}") {
		t.Fatalf("comando e porta da stack: %q %d", spec.StartCommand, spec.PreviewPort)
	}
	if err := ValidateInitialFiles(spec.InitialFiles); err != nil {
		t.Fatalf("arquivos iniciais da stack: %v", err)
	}
	if err := ValidatePreview(spec.StartCommand, spec.PreviewPort); err != nil {
		t.Fatal(err)
	}
}

func TestApplyBlocksKeepsWhatTheAdminSet(t *testing.T) {
	files := `[{"path":"compose.yaml","content":"services: {}\n"}]`
	spec, err := applyBlocks(VersionSpec{Stack: "streamlit", InitialFiles: files, StartCommand: "python app.py", PreviewPort: 5000})
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]string
	if err := json.Unmarshal([]byte(spec.InitialFiles), &got); err != nil || len(got) != 1 {
		t.Fatalf("os arquivos do admin devem valer: %s", spec.InitialFiles)
	}
	if spec.StartCommand != "python app.py" || spec.PreviewPort != 5000 {
		t.Fatalf("comando e porta do admin devem valer: %+v", spec)
	}
}

func TestApplyBlocksWithoutSelectionChangesNothing(t *testing.T) {
	in := VersionSpec{AgentsMD: "texto livre"}
	out, err := applyBlocks(in)
	if err != nil || out != in {
		t.Fatalf("sem blocos nada muda: %+v %v", out, err)
	}
}

func TestApplyBlocksRejectsUnknownBlocks(t *testing.T) {
	for _, bad := range []VersionSpec{{Stack: "nao-existe"}, {PromptProfile: "x"}, {PromptWorkflow: "y"}} {
		if _, err := applyBlocks(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: esperava ErrInvalid, veio %v", bad, err)
		}
	}
}

func TestAgentsMDForUsesBlocksOnlyWhenSelected(t *testing.T) {
	legacy := &Version{AgentsMD: "# Meu texto\n"}
	if got, err := legacy.AgentsMDFor(PromptContext("pt-BR", "app", nil)); err != nil || got != "# Meu texto\n" {
		t.Fatalf("versão antiga mantém o texto como está: %q %v", got, err)
	}
	blocks := &Version{AgentsMD: "Regra extra.", Stack: "streamlit", PromptProfile: "leigo", PromptWorkflow: "publicar-direto"}
	got, err := blocks.AgentsMDFor(PromptContext("pt-BR", "vendas", nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "## Stack: Streamlit") || !strings.Contains(got, "Regra extra.") || !strings.Contains(got, "~/vendas") {
		t.Fatalf("composição:\n%s", got)
	}
	if !strings.Contains(got, "Responda sempre em português do Brasil") || !strings.Contains(got, "**Pré-visualizar**") {
		t.Fatalf("idioma e botões em português:\n%s", got)
	}
}

func TestAgentsMDForFollowsTheSystemLanguage(t *testing.T) {
	v := &Version{Stack: "react", PromptProfile: "avancado", PromptWorkflow: "publicar-direto"}
	got, err := v.AgentsMDFor(PromptContext("en-US", "sales", nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Responda sempre em English") || !strings.Contains(got, "**Preview**") || !strings.Contains(got, "**Publish changes**") {
		t.Fatalf("idioma e botões em inglês:\n%s", got)
	}
	if strings.Contains(got, "{{") {
		t.Fatalf("sobrou marcador sem trocar:\n%s", got)
	}
}

func TestApplyBlocksStoresOptionDefaultsAndRejectsBadOptions(t *testing.T) {
	spec, err := applyBlocks(VersionSpec{Stack: "react", PromptOptions: `{"tests":"automatizados"}`, VisualIdentity: true})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := ParsePromptOptions(spec.PromptOptions)
	if err != nil || opts["tests"] != "automatizados" || opts["reuse"] != "avaliar" || opts["autonomy"] != "nenhum" {
		t.Fatalf("opções gravadas: %v %v", opts, err)
	}
	if !spec.VisualIdentity || spec.PreviewPort != 3000 {
		t.Fatalf("identidade visual e porta da stack react: %+v", spec)
	}
	for _, bad := range []string{`{"nao-existe":"x"}`, `{"tests":"nao-existe"}`, `{"tests":"../core"}`, `[1]`} {
		if _, err := applyBlocks(VersionSpec{Stack: "streamlit", PromptOptions: bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: esperava ErrInvalid, veio %v", bad, err)
		}
	}
}
