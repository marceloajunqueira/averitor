package recipes

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePreview(t *testing.T) {
	ok := []struct {
		cmd  string
		port int
	}{
		{"", 0},
		{"", 8501},
		{"streamlit run app.py --server.port={{preview.port}}", 8501},
		{"serve {{ preview.basePath }} {{preview.port}}", 1024},
		{"x", 65535},
		{strings.Repeat("a", MaxStartCommand), 3000},
	}
	for _, c := range ok {
		if err := ValidatePreview(c.cmd, c.port); err != nil {
			t.Errorf("%q porta %d deveria valer: %v", c.cmd, c.port, err)
		}
	}
	bad := []struct {
		name string
		cmd  string
		port int
	}{
		{"longo", strings.Repeat("a", MaxStartCommand+1), 3000},
		{"quebra de linha", "a\nb", 3000},
		{"retorno de carro", "a\rb", 3000},
		{"marcador desconhecido", "run {{ai.apiKey}}", 3000},
		{"porta baixa", "x", 1023},
		{"porta alta", "x", 65536},
		{"porta do agente", "x", EditorPort},
		{"porta negativa", "", -1},
		{"comando sem porta", "streamlit run app.py", 0},
	}
	for _, c := range bad {
		if err := ValidatePreview(c.cmd, c.port); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s deveria ser inválido: %v", c.name, err)
		}
	}
}

func TestValidatePreviewCountsCharactersNotBytes(t *testing.T) {
	if err := ValidatePreview(strings.Repeat("ç", MaxStartCommand), 3000); err != nil {
		t.Fatalf("1024 caracteres acentuados deveriam valer: %v", err)
	}
}

func TestRenderStartCommand(t *testing.T) {
	got := RenderStartCommand("app --port={{preview.port}} --base={{ preview.basePath }}", 8501, "/w/orcamento/preview")
	if got != "app --port=8501 --base=/w/orcamento/preview" {
		t.Fatalf("comando: %q", got)
	}
}
