package defaultrecipe

import (
	"testing"

	"github.com/craftero/craftero/internal/prompts"
	"github.com/craftero/craftero/internal/recipes"
)

func TestDefaultRecipeComesWithPreviewCommandAndPort(t *testing.T) {
	spec, err := Spec("r", "p")
	if err != nil {
		t.Fatal(err)
	}
	if spec.PreviewPort != 8501 || spec.StartCommand == "" {
		t.Fatalf("a Receita padrão precisa vir com comando e porta (Streamlit na 8501): %+v", spec)
	}
	if err := recipes.ValidatePreview(spec.StartCommand, spec.PreviewPort); err != nil {
		t.Fatalf("comando e porta da Receita padrão são inválidos: %v", err)
	}
}

func TestDefaultRecipeUsesPromptBlocks(t *testing.T) {
	spec, err := Spec("r", "p")
	if err != nil {
		t.Fatal(err)
	}
	sel := prompts.Selection{Profile: spec.PromptProfile, Workflow: spec.PromptWorkflow, Stack: spec.Stack}
	if sel.Stack != "streamlit" || sel.Profile != prompts.DefaultProfile || sel.Workflow != prompts.DefaultWorkflow {
		t.Fatalf("blocos da Receita padrão: %+v", sel)
	}
	if err := prompts.Validate(sel); err != nil {
		t.Fatal(err)
	}
	if spec.AgentsMD != "" {
		t.Fatal("o texto livre da Receita padrão fica vazio: as instruções vêm dos blocos")
	}
}
