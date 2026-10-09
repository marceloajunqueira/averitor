package recipes

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// EditorPort é a porta da interface do agente no ambiente; a prévia não pode usá-la.
const EditorPort = 13337

// MaxStartCommand é o tamanho máximo do comando de início do app, em caracteres.
const MaxStartCommand = 1024

// Marcadores aceitos no comando de início do app.
const (
	PreviewPortMarker     = "preview.port"
	PreviewBasePathMarker = "preview.basePath"
)

// ValidatePreview confere o comando de início e a porta da prévia: o comando tem até 1024 caracteres, sem quebra de linha,
// e só aceita {{preview.port}} e {{preview.basePath}}; a porta é 0 ou fica entre 1024 e 65535, diferente de 13337, e é
// obrigatória quando há comando.
func ValidatePreview(startCommand string, port int) error {
	if utf8.RuneCountInString(startCommand) > MaxStartCommand {
		return fmt.Errorf("%w: comando de início com mais de %d caracteres", ErrInvalid, MaxStartCommand)
	}
	if strings.ContainsAny(startCommand, "\r\n") {
		return fmt.Errorf("%w: comando de início com quebra de linha", ErrInvalid)
	}
	for _, m := range placeholderRe.FindAllStringSubmatch(startCommand, -1) {
		if name := strings.TrimSpace(m[1]); name != PreviewPortMarker && name != PreviewBasePathMarker {
			return fmt.Errorf("%w: marcador desconhecido no comando de início: {{%s}}", ErrInvalid, name)
		}
	}
	if port != 0 && (port < 1024 || port > 65535 || port == EditorPort) {
		return fmt.Errorf("%w: porta da prévia", ErrInvalid)
	}
	if strings.TrimSpace(startCommand) != "" && port == 0 {
		return fmt.Errorf("%w: a porta da prévia é obrigatória quando há comando de início", ErrInvalid)
	}
	return nil
}

// RenderStartCommand troca os marcadores do comando de início pela porta e pelo caminho público da prévia.
func RenderStartCommand(startCommand string, port int, basePath string) string {
	return ReplacePlaceholders(startCommand, func(name string) any {
		if name == PreviewPortMarker {
			return strconv.Itoa(port)
		}
		return basePath
	})
}
