// Package prompts monta o AGENTS.md dos ambientes a partir de blocos com tipo (núcleo, perfil, fluxo, opções, identidade
// visual e stack) e guarda as stacks, que trazem junto os arquivos iniciais, o comando da prévia e as instruções. Não
// depende de outros pacotes do Averitor, para que as Receitas possam usá-lo.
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

// all: leva junto os arquivos que começam com ponto (.gitignore, .streamlit/) dos modelos das stacks.
//
//go:embed all:blocks all:stacks
var content embed.FS

// Padrões aplicados quando a Receita escolhe só parte dos blocos.
const (
	DefaultProfile  = "leigo"
	DefaultWorkflow = "publicar-direto"
	// DefaultStack é a stack da Receita padrão e a primeira da lista de escolha.
	DefaultStack = "streamlit"
)

// OptionNone é o valor de uma opção que não acrescenta texto ao AGENTS.md.
const OptionNone = "nenhum"

// Padrões usados quando o texto montado não recebe o idioma, os botões ou a cor da marca.
const (
	DefaultLanguage   = "português do Brasil"
	DefaultBrandColor = "#0f766e"
)

// ErrUnknown indica um bloco que não existe.
var ErrUnknown = errors.New("bloco de instruções desconhecido")

// optionDefaults lista as opções de instrução na ordem em que entram no texto, com o valor padrão de cada uma.
// Os valores vêm dos arquivos de blocks/option/<nome>/, mais OptionNone.
var optionDefaults = []struct{ Name, Default string }{
	{"reuse", "avaliar"}, {"autonomy", OptionNone}, {"tests", OptionNone}, {"docs", OptionNone},
}

// Option descreve uma opção de instrução que o admin escolhe na Receita.
type Option struct {
	Name    string   `json:"name"`
	Values  []string `json:"values"`
	Default string   `json:"default"`
}

// Options lista as opções de instrução e os valores de cada uma (OptionNone primeiro).
func Options() []Option {
	out := make([]Option, 0, len(optionDefaults))
	for _, o := range optionDefaults {
		out = append(out, Option{Name: o.Name, Default: o.Default, Values: append([]string{OptionNone}, names("blocks/option/"+o.Name)...)})
	}
	return out
}

// Selection diz quais blocos a Receita escolheu; vazia, a Receita usa só o texto livre (AGENTS.md próprio).
// Options traz o valor escolhido de cada opção (nome -> valor); o que faltar recebe o padrão.
type Selection struct {
	Profile        string
	Workflow       string
	Stack          string
	Options        map[string]string
	VisualIdentity bool
}

// IsZero diz se nada foi escolhido.
func (s Selection) IsZero() bool {
	return s.Profile == "" && s.Workflow == "" && s.Stack == "" && len(s.Options) == 0 && !s.VisualIdentity
}

// WithDefaults completa perfil, fluxo e opções quando algum bloco foi escolhido; sem escolha nenhuma, devolve a seleção vazia.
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
	opts := make(map[string]string, len(optionDefaults))
	for _, o := range optionDefaults {
		if v := s.Options[o.Name]; v != "" {
			opts[o.Name] = v
		} else {
			opts[o.Name] = o.Default
		}
	}
	s.Options = opts
	return s
}

// File é um arquivo inicial do repositório do app.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Stack é a tecnologia do app: arquivos iniciais, comando e porta da prévia, e as instruções para a IA.
// LogoDir é a pasta do repositório onde o logotipo da empresa fica quando o app segue a identidade visual.
type Stack struct {
	ID           string
	StartCommand string
	PreviewPort  int
	LogoDir      string
	Files        []File
	instructions string
	branded      []File
}

// Buttons são os nomes, no idioma da pessoa, dos botões da barra do topo citados nas instruções.
type Buttons struct {
	Preview   string
	Publish   string
	Variables string
}

func (b Buttons) filled() Buttons {
	if b.Preview == "" {
		b.Preview = "Pré-visualizar"
	}
	if b.Publish == "" {
		b.Publish = "Publicar alterações"
	}
	if b.Variables == "" {
		b.Variables = "Variáveis"
	}
	return b
}

// Context traz os dados do app que entram no texto. Language é o nome do idioma por extenso ("English"); Brand é a marca
// da empresa, usada quando a seleção pede a identidade visual.
type Context struct {
	AppName  string
	Language string
	Buttons  Buttons
	Brand    *Brand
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

// Stacks lista as stacks disponíveis, com a padrão (DefaultStack) na frente.
func Stacks() []string {
	all := names("stacks")
	sort.SliceStable(all, func(i, j int) bool { return all[i] == DefaultStack && all[j] != DefaultStack })
	return all
}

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
		LogoDir      string `json:"logoDir"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	text, err := content.ReadFile(path.Join(dir, "instructions.md"))
	if err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	st := Stack{ID: id, StartCommand: meta.StartCommand, PreviewPort: meta.PreviewPort, LogoDir: meta.LogoDir, instructions: strings.TrimSpace(string(text))}
	if st.Files, err = readFiles(path.Join(dir, "files")); err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	if st.branded, err = readFiles(path.Join(dir, "branded")); err != nil {
		return Stack{}, fmt.Errorf("stack %q: %w", id, err)
	}
	return st, nil
}

// readFiles lê os arquivos de uma pasta embutida, em ordem estável; pasta ausente dá lista vazia.
func readFiles(dir string) ([]File, error) {
	var out []File
	err := fs.WalkDir(content, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := content.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: strings.TrimPrefix(p, dir+"/"), Content: string(b)})
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// optionBlock devolve o texto da opção; OptionNone não tem texto.
func optionBlock(name, value string) (string, error) {
	if value == OptionNone {
		return "", nil
	}
	if !validID(name) || !validID(value) {
		return "", fmt.Errorf("%w: opção %s=%q", ErrUnknown, name, value)
	}
	b, err := content.ReadFile(path.Join("blocks", "option", name, value+".md"))
	if err != nil {
		return "", fmt.Errorf("%w: opção %s=%q", ErrUnknown, name, value)
	}
	return strings.TrimSpace(string(b)), nil
}

// Validate confere se os blocos escolhidos existem.
func Validate(sel Selection) error {
	if sel.IsZero() {
		return nil
	}
	for name := range sel.Options {
		known := false
		for _, o := range optionDefaults {
			known = known || o.Name == name
		}
		if !known {
			return fmt.Errorf("%w: opção %q", ErrUnknown, name)
		}
	}
	sel = sel.filled()
	if _, err := block("profile", sel.Profile); err != nil {
		return err
	}
	if _, err := block("workflow", sel.Workflow); err != nil {
		return err
	}
	for _, o := range optionDefaults {
		if _, err := optionBlock(o.Name, sel.Options[o.Name]); err != nil {
			return err
		}
	}
	if sel.Stack != "" {
		if _, err := StackByID(sel.Stack); err != nil {
			return err
		}
	}
	return nil
}

// Compose monta o AGENTS.md na ordem fixa: núcleo, perfil, fluxo, opções, stack, identidade visual, instruções da Receita
// e contexto do app. Os marcadores ({{preview.port}}, {{app.name}}, {{language}} e {{button.*}}) valem só nos blocos da
// plataforma, não no texto da Receita.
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
	for _, o := range optionDefaults {
		text, err := optionBlock(o.Name, sel.Options[o.Name])
		if err != nil {
			return "", err
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	port := ""
	var stack *Stack
	if sel.Stack != "" {
		st, err := StackByID(sel.Stack)
		if err != nil {
			return "", err
		}
		stack = &st
		port = fmt.Sprint(st.PreviewPort)
		parts = append(parts, st.instructions)
	}
	lang := ctx.Language
	if lang == "" {
		lang = DefaultLanguage
	}
	btn := ctx.Buttons.filled()
	vars := strings.NewReplacer("{{preview.port}}", port, "{{app.name}}", ctx.AppName, "{{language}}", lang,
		"{{button.preview}}", btn.Preview, "{{button.publish}}", btn.Publish, "{{button.variables}}", btn.Variables)
	for i := range parts {
		parts[i] = vars.Replace(parts[i])
	}
	if sel.VisualIdentity && ctx.Brand != nil {
		text, err := brandBlock(*ctx.Brand, stack)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	if text := strings.TrimSpace(recipeText); text != "" {
		parts = append(parts, "## Instruções desta Receita\n\n"+text)
	}
	if ctx.AppName != "" {
		parts = append(parts, fmt.Sprintf("## Este app\n\nO app se chama **%s** e a pasta de trabalho é `~/%s`.", ctx.AppName, ctx.AppName))
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}
