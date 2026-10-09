package recipes

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateInitialFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		in string
		ok bool
	}{
		"vazio":            {"", false},
		"lista vazia":      {"[]", false},
		"sem compose":      {`[{"path":"app.py","content":"x"}]`, false},
		"compose na pasta": {`[{"path":"sub/compose.yaml","content":"x"}]`, false},
		"arquivos":         {`[{"path":"compose.yaml","content":"x"},{"path":"/app/main.py","content":""}]`, true},
		"não é lista":      {`{"path":"a"}`, false},
		"sem caminho":      {`[{"path":" ","content":"x"}]`, false},
		"sobe pasta":       {`[{"path":"../x","content":"x"}]`, false},
		"barra invertida":  {`[{"path":"a\\b","content":"x"}]`, false},
		"pasta":            {`[{"path":"a/","content":"x"}]`, false},
		"repetido":         {`[{"path":"a","content":"1"},{"path":"/a","content":"2"}]`, false},
	} {
		err := ValidateInitialFiles(tc.in)
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrInvalid)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := ValidateInitialFiles(""); !errors.Is(err, ErrInitialFilesRequired) || !errors.Is(err, ErrInvalid) {
		t.Errorf("sem arquivos = %v", err)
	}
	big := `[{"path":"compose.yaml","content":"` + strings.Repeat("x", MaxInitialFilesBytes+1) + `"}]`
	if ValidateInitialFiles(big) == nil {
		t.Error("o tamanho total tem limite")
	}
}
