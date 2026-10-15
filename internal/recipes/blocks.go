package recipes

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/craftero/craftero/internal/i18n"
	"github.com/craftero/craftero/internal/prompts"
)

// ParsePromptOptions lê o JSON das opções de instrução (nome -> valor); vazio dá um mapa vazio.
func ParsePromptOptions(raw string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("%w: opções de instruções precisam ser um objeto nome -> valor", ErrInvalid)
	}
	return out, nil
}

// PromptSelection devolve os blocos de instruções escolhidos pela versão; vazia, a versão usa só o agents_md.
func (v *Version) PromptSelection() prompts.Selection {
	opts, _ := ParsePromptOptions(v.PromptOptions)
	return prompts.Selection{Profile: v.PromptProfile, Workflow: v.PromptWorkflow, Stack: v.Stack, Options: opts, VisualIdentity: v.VisualIdentity}
}

// PromptContext reúne o que o texto montado precisa saber do app e do idioma do sistema: o nome do idioma, os nomes dos
// botões da barra do topo nesse idioma e a marca da empresa (usada só se a versão pede a identidade visual).
func PromptContext(lang, appName string, brand *prompts.Brand) prompts.Context {
	return prompts.Context{
		AppName:  appName,
		Language: i18n.T(lang, "language.name", nil),
		Buttons: prompts.Buttons{
			Preview:   i18n.T(lang, "prompt.button.preview", nil),
			Publish:   i18n.T(lang, "prompt.button.publish", nil),
			Variables: i18n.T(lang, "prompt.button.variables", nil),
		},
		Brand: brand,
	}
}

// ComposePrompt monta o AGENTS.md: sem blocos escolhidos, é o texto da Receita como está; com eles, a composição de prompts.Compose.
func ComposePrompt(sel prompts.Selection, agentsMD string, ctx prompts.Context) (string, error) {
	if sel.IsZero() {
		return agentsMD, nil
	}
	return prompts.Compose(sel, agentsMD, ctx)
}

// AgentsMDFor devolve o AGENTS.md da versão para o app.
func (v *Version) AgentsMDFor(ctx prompts.Context) (string, error) {
	return ComposePrompt(v.PromptSelection(), v.AgentsMD, ctx)
}

// applyBlocks confere os blocos escolhidos, completa perfil, fluxo e opções com os padrões e, quando há stack, preenche o
// que a versão deixou em branco (arquivos iniciais, comando e porta da prévia) com o que a stack traz.
func applyBlocks(spec VersionSpec) (VersionSpec, error) {
	opts, err := ParsePromptOptions(spec.PromptOptions)
	if err != nil {
		return spec, err
	}
	sel := prompts.Selection{Profile: spec.PromptProfile, Workflow: spec.PromptWorkflow, Stack: spec.Stack, Options: opts, VisualIdentity: spec.VisualIdentity}
	if err := prompts.Validate(sel); err != nil {
		return spec, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	sel = sel.WithDefaults()
	spec.PromptProfile, spec.PromptWorkflow, spec.Stack = sel.Profile, sel.Workflow, sel.Stack
	if !sel.IsZero() {
		raw, err := json.Marshal(sel.Options)
		if err != nil {
			return spec, err
		}
		spec.PromptOptions = string(raw)
	}
	if sel.Stack == "" {
		return spec, nil
	}
	st, err := prompts.StackByID(sel.Stack)
	if err != nil {
		return spec, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if blankFiles(spec.InitialFiles) {
		raw, err := json.Marshal(st.Files)
		if err != nil {
			return spec, err
		}
		spec.InitialFiles = string(raw)
	}
	if strings.TrimSpace(spec.StartCommand) == "" && spec.PreviewPort == 0 {
		spec.StartCommand, spec.PreviewPort = st.StartCommand, st.PreviewPort
	}
	return spec, nil
}

func blankFiles(raw string) bool {
	switch strings.TrimSpace(raw) {
	case "", "[]", "null":
		return true
	}
	return false
}
