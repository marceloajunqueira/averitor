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
	if got, err := legacy.AgentsMDFor("app"); err != nil || got != "# Meu texto\n" {
		t.Fatalf("versão antiga mantém o texto como está: %q %v", got, err)
	}
	blocks := &Version{AgentsMD: "Regra extra.", Stack: "streamlit", PromptProfile: "leigo", PromptWorkflow: "publicar-direto"}
	got, err := blocks.AgentsMDFor("vendas")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "## Stack: Streamlit") || !strings.Contains(got, "Regra extra.") || !strings.Contains(got, "~/vendas") {
		t.Fatalf("composição:\n%s", got)
	}
}
