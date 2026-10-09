package recipes

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Limites dos arquivos iniciais de uma versão: eles vão para o repositório do app na criação.
const (
	MaxInitialFiles      = 200
	MaxInitialFilesBytes = 1 << 20 // abaixo do limite de corpo da API (2 MB), que ainda leva o resto da Receita
)

// ComposeFile é o arquivo que o destino de publicação lê na raiz do repositório; sem ele o app não é publicado.
const ComposeFile = "compose.yaml"

// ErrInitialFilesRequired indica uma versão sem os arquivos iniciais mínimos (o repositório do app nasceria vazio).
var ErrInitialFilesRequired = fmt.Errorf("%w: a Receita precisa de arquivos iniciais com o %s", ErrInvalid, ComposeFile)

// ValidateInitialFiles confere a lista de arquivos iniciais ([{"path": "...", "content": "..."}]): precisa existir e
// trazer o compose.yaml; caminhos relativos, sem ".." e sem repetição, dentro dos limites de quantidade e de tamanho.
func ValidateInitialFiles(raw string) error {
	var files []struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &files); err != nil {
			return fmt.Errorf("%w: arquivos iniciais precisam ser uma lista de {path, content}", ErrInvalid)
		}
	}
	if len(files) > MaxInitialFiles {
		return fmt.Errorf("%w: arquivos iniciais: no máximo %d arquivos", ErrInvalid, MaxInitialFiles)
	}
	seen := map[string]bool{}
	total := 0
	for _, f := range files {
		p := strings.TrimPrefix(strings.TrimSpace(f.Path), "/")
		if p == "" || strings.Contains(p, "..") || strings.ContainsAny(p, "\\\x00") || strings.HasSuffix(p, "/") {
			return fmt.Errorf("%w: arquivos iniciais: caminho inválido %q", ErrInvalid, f.Path)
		}
		if seen[p] {
			return fmt.Errorf("%w: arquivos iniciais: caminho repetido %q", ErrInvalid, p)
		}
		seen[p] = true
		total += len(f.Content)
	}
	if total > MaxInitialFilesBytes {
		return fmt.Errorf("%w: arquivos iniciais: no máximo %d MB no total", ErrInvalid, MaxInitialFilesBytes>>20)
	}
	if !seen[ComposeFile] {
		return ErrInitialFilesRequired
	}
	return nil
}
