package prompts

import (
	"fmt"
	"html"
	"path"
	"regexp"
	"sort"
	"strings"
)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Brand é a identidade visual da empresa que entra nas instruções e no modelo inicial do app.
type Brand struct {
	Name    string
	Color   string // #rrggbb; vazio = DefaultBrandColor
	Logo    []byte // vazio = sem logotipo
	LogoExt string // extensão do logotipo, sem ponto (png, jpg ou webp)
}

func (b Brand) color() string {
	if hexColor.MatchString(b.Color) {
		return strings.ToLower(b.Color)
	}
	return DefaultBrandColor
}

// logoFile é o nome do arquivo do logotipo dentro da pasta da stack; vazio sem logotipo.
func (b Brand) logoFile() string {
	if len(b.Logo) == 0 || b.LogoExt == "" {
		return ""
	}
	return "logo." + b.LogoExt
}

// escapeLiteral deixa o texto seguro dentro de uma string entre aspas duplas (Python, TypeScript, TOML).
func escapeLiteral(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", " ").Replace(s)
}

// LogoPath é o caminho do logotipo no repositório do app; vazio se a stack não tem pasta de logotipo ou não há logotipo.
func (s Stack) LogoPath(b Brand) string {
	if s.LogoDir == "" || b.logoFile() == "" {
		return ""
	}
	return path.Join(s.LogoDir, b.logoFile())
}

// BrandFiles devolve só os arquivos que a identidade visual acrescenta ou troca no modelo inicial: os modelos de branded/ e o
// logotipo na pasta da stack.
func (s Stack) BrandFiles(b Brand) []File {
	r := strings.NewReplacer("{{brand.name}}", escapeLiteral(b.Name), "{{brand.name_html}}", html.EscapeString(b.Name),
		"{{brand.color}}", b.color(), "{{brand.logo_file}}", b.logoFile())
	out := make([]File, 0, len(s.branded)+1)
	for _, f := range s.branded {
		out = append(out, File{Path: f.Path, Content: r.Replace(f.Content)})
	}
	if p := s.LogoPath(b); p != "" {
		out = append(out, File{Path: p, Content: string(b.Logo)})
	}
	return out
}

// WithBrand devolve os arquivos iniciais da stack com a identidade visual aplicada (ver BrandFiles).
func (s Stack) WithBrand(b Brand) []File {
	return MergeFiles(s.Files, s.BrandFiles(b))
}

// MergeFiles junta as listas em ordem estável de caminho; o arquivo de extra vale sobre o de base de mesmo caminho.
func MergeFiles(base, extra []File) []File {
	files := append([]File(nil), base...)
	for _, f := range extra {
		replaced := false
		for i := range files {
			if files[i].Path == f.Path {
				files[i], replaced = f, true
				break
			}
		}
		if !replaced {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files
}

// brandBlock monta a seção de identidade visual; o logotipo só é citado quando a stack tem onde guardá-lo.
func brandBlock(b Brand, st *Stack) (string, error) {
	text, err := readBlock("blocks/visual-identity.md")
	if err != nil {
		return "", err
	}
	bullet := ""
	if st != nil && st.LogoPath(b) != "" {
		logo, err := readBlock("blocks/visual-identity-logo.md")
		if err != nil {
			return "", err
		}
		bullet = strings.ReplaceAll(logo, "{{brand.logo}}", st.LogoPath(b)) + "\n"
	}
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = "Craftero"
	}
	text = strings.ReplaceAll(text, "{{brand.logo_bullet}}", bullet)
	return strings.NewReplacer("{{brand.name}}", name, "{{brand.color}}", b.color()).Replace(text), nil
}

func readBlock(name string) (string, error) {
	raw, err := content.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("bloco %s: %w", name, err)
	}
	return strings.TrimSpace(string(raw)), nil
}
