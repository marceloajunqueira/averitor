// Package prompts monta o AGENTS.md dos ambientes a partir de blocos com tipo (núcleo, perfil, fluxo e stack) e guarda as
// stacks, que trazem junto os arquivos iniciais, o comando da prévia e as instruções. Não depende de outros pacotes do
// Craftero, para que as Receitas possam usá-lo.
package prompts

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed blocks stacks
var content embed.FS

// Padrões aplicados quando a Receita escolhe só parte dos blocos.
const (
	DefaultProfile  = "leigo"
	DefaultWorkflow = "publicar-direto"
)

// ErrUnknown indica um bloco que não existe.
var ErrUnknown = errors.New("bloco de instruções desconhecido")

// Selection diz quais blocos a Receita escolheu; vazia, a Receita usa só o texto livre (AGENTS.md próprio).
type Selection struct {
	Profile  string
	Workflow string
	Stack    string
}

// IsZero diz se nada foi escolhido.
func (s Selection) IsZero() bool { return s == Selection{} }

// WithDefaults completa perfil e fluxo quando algum bloco foi escolhido; sem escolha nenhuma, devolve a seleção vazia.
func (s Selection) WithDefaults() Selection {
	if s.IsZero() {
		return s
	}
	return s.filled()
}

func (s Selection) filled() Selection {
	if s.Profile == "" {
		s.Profile = DefaultProfile
	}
	if s.Workflow == "" {
		s.Workflow = DefaultWorkflow
	}
	return s
}

// File é um arquivo inicial do repositório do app.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Stack é a tecnologia do app: arquivos iniciais, comando e porta da prévia, e as instruções para a IA.
type Stack struct {
	ID           string
	StartCommand string
	PreviewPort  int
	Files        []File
	instructions string
}

// Context traz os dados do app que entram no texto.
type Context struct {
	AppName string
}

func names(dir string) []string {
	entries, err := fs.ReadDir(content, dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".md"))
	}
	sort.Strings(out)
	return out
}

// Profiles lista os perfis de público disponíveis.
func Profiles() []string { return names("blocks/profile") }

// Workflows lista os fluxos de publicação disponíveis.
func Workflows() []string { return names("blocks/workflow") }

// Stacks lista as stacks disponíveis.
func Stacks() []string { return names("stacks") }

// validID impede que um identificador saia da pasta dos blocos.
func validID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\.`)
}

func block(kind, id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("%w: %s %q", ErrUnknown, kind, id)
	}
	b, err := content.ReadFile(path.Join("blocks", kind, id+".md"))
	if err != nil {
		return "", fmt.Errorf("%w: %s %q", ErrUnknown, kind, id)
	}
	return strings.TrimSpace(string(b)), nil
}

// StackByID carrega a stack, com os arquivos iniciais em ordem estável.
func StackByID(id string) (Stack, error) {
	if !validID(id) {
		return Stack{}, fmt.Errorf("%w: stack %q", ErrUnknown, id)
	}
	dir := path.Join("stacks", id)
	raw, err := content.ReadFile(path.Join(dir, "stack.json"))
	if err != nil {
		return Stack{}, fmt.Errorf("%w: stack %q", ErrUnknown, id)
	}
	var meta struct {
		StartCommand string `json:"startCommand"`
		PreviewPort  int    `json:"previewPort"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	text, err := content.ReadFile(path.Join(dir, "instructions.md"))
	if err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	st := Stack{ID: id, StartCommand: meta.StartCommand, PreviewPort: meta.PreviewPort, instructions: strings.TrimSpace(string(text))}
	filesDir := path.Join(dir, "files")
	err = fs.WalkDir(content, filesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := content.ReadFile(p)
		if err != nil {
			return err
		}
		st.Files = append(st.Files, File{Path: strings.TrimPrefix(p, filesDir+"/"), Content: string(b)})
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	sort.Slice(st.Files, func(i, j int) bool { return st.Files[i].Path < st.Files[j].Path })
	return st, nil
}

// Validate confere se os blocos escolhidos existem.
func Validate(sel Selection) error {
	if sel.IsZero() {
		return nil
	}
	sel = sel.filled()
	if _, err := block("profile", sel.Profile); err != nil {
		return err
	}
	if _, err := block("workflow", sel.Workflow); err != nil {
		return err
	}
	if sel.Stack != "" {
		if _, err := StackByID(sel.Stack); err != nil {
			return err
		}
	}
	return nil
}

// Compose monta o AGENTS.md na ordem fixa: núcleo, perfil, fluxo, stack, instruções da Receita e contexto do app.
// Os marcadores {{preview.port}} e {{app.name}} valem só nos blocos da plataforma, não no texto da Receita.
func Compose(sel Selection, recipeText string, ctx Context) (string, error) {
	sel = sel.filled()
	core, err := content.ReadFile("blocks/core.md")
	if err != nil {
		return "", err
	}
	parts := []string{strings.TrimSpace(string(core))}
	for _, b := range []struct{ kind, id string }{{"profile", sel.Profile}, {"workflow", sel.Workflow}} {
		text, err := block(b.kind, b.id)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	port := ""
	if sel.Stack != "" {
		st, err := StackByID(sel.Stack)
		if err != nil {
			return "", err
		}
		port = fmt.Sprint(st.PreviewPort)
		parts = append(parts, st.instructions)
	}
	vars := strings.NewReplacer("{{preview.port}}", port, "{{app.name}}", ctx.AppName)
	for i := range parts {
		parts[i] = vars.Replace(parts[i])
	}
	if text := strings.TrimSpace(recipeText); text != "" {
		parts = append(parts, "## Instruções desta Receita\n\n"+text)
	}
	if ctx.AppName != "" {
		parts = append(parts, fmt.Sprintf("## Este app\n\nO app se chama **%s** e a pasta de trabalho é `~/%s`.", ctx.AppName, ctx.AppName))
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}
