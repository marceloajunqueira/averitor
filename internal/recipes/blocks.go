package recipes

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/craftero/craftero/internal/prompts"
)

// PromptSelection devolve os blocos de instruções escolhidos pela versão; vazia, a versão usa só o agents_md.
func (v *Version) PromptSelection() prompts.Selection {
	return prompts.Selection{Profile: v.PromptProfile, Workflow: v.PromptWorkflow, Stack: v.Stack}
}

// ComposePrompt monta o AGENTS.md: sem blocos escolhidos, é o texto da Receita como está; com eles, a composição de prompts.Compose.
func ComposePrompt(sel prompts.Selection, agentsMD, appName string) (string, error) {
	if sel.IsZero() {
		return agentsMD, nil
	}
	return prompts.Compose(sel, agentsMD, prompts.Context{AppName: appName})
}

// AgentsMDFor devolve o AGENTS.md da versão para o app.
func (v *Version) AgentsMDFor(appName string) (string, error) {
	return ComposePrompt(v.PromptSelection(), v.AgentsMD, appName)
}

// applyBlocks confere os blocos escolhidos, completa perfil e fluxo com os padrões e, quando há stack, preenche o que a
// versão deixou em branco (arquivos iniciais, comando e porta da prévia) com o que a stack traz.
func applyBlocks(spec VersionSpec) (VersionSpec, error) {
	sel := prompts.Selection{Profile: spec.PromptProfile, Workflow: spec.PromptWorkflow, Stack: spec.Stack}
	if err := prompts.Validate(sel); err != nil {
		return spec, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	sel = sel.WithDefaults()
	spec.PromptProfile, spec.PromptWorkflow, spec.Stack = sel.Profile, sel.Workflow, sel.Stack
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
