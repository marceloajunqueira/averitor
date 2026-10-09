package defaultrecipe

import (
	"testing"

	"github.com/craftero/craftero/internal/recipes"
)

func TestDefaultRecipeComesWithPreviewCommandAndPort(t *testing.T) {
	spec, err := Spec("r", "p")
	if err != nil {
		t.Fatal(err)
	}
	if spec.StartCommand != StartCommand || spec.PreviewPort != PreviewPort {
		t.Fatalf("a Receita padrão precisa vir com comando e porta: %+v", spec)
	}
	if spec.PreviewPort != 8501 {
		t.Fatalf("o app inicial usa o Streamlit na 8501: %d", spec.PreviewPort)
	}
	if err := recipes.ValidatePreview(spec.StartCommand, spec.PreviewPort); err != nil {
		t.Fatalf("comando e porta da Receita padrão são inválidos: %v", err)
	}
}
