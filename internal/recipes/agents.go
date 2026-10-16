package recipes

import "github.com/averitor/averitor/internal/config"

// Tipos de interface de um agente de código.
const (
	KindIDE  = "ide"  // o ambiente abre o code-server
	KindChat = "chat" // o ambiente abre só a interface de conversa do agente
)

// Tipos de chave de IA que um agente pode aceitar (ver aikeys.Kind).
const (
	KeyOpenAI  = "openai"
	KeyAzure   = "azure"
	KeyFoundry = "foundry"
)

// Captura de ações da IA: comandos e arquivos (full) ou só os arquivos alterados (files).
const (
	ActionAuditFull  = "full"
	ActionAuditFiles = "files"
)

// Agentes de código dos agentes de conversa (sem code-server).
const (
	AgentOpenCode  = "opencode"
	AgentOpenHands = "openhands"
)

// AgentSpec descreve um agente de código; a tabela abaixo é a única fonte do que muda de agente para agente.
// Os geradores de configuração ficam em internal/workspaces, por ID, para não criar ciclo de importação.
type AgentSpec struct {
	ID             string
	Kind           string
	ImageSuffix    string   // acrescentado ao nome da imagem padrão (config.AgentImage)
	ReadyPath      string   // caminho que o proxy sonda em _ready dentro do contêiner
	KeyKinds       []string // vazio = não usa a chave de IA do app
	MinContext     int      // 0 = sem exigência
	DescriptionKey string
	ActionAudit    string
	// Released fica falso até os portões técnicos do agente passarem (tasks.md T002 a T005).
	Released bool
}

// IsChat diz se o agente abre só a interface de conversa.
func (a AgentSpec) IsChat() bool { return a.Kind == KindChat }

// AcceptsKey diz se o tipo de chave é aceito pelo agente.
func (a AgentSpec) AcceptsKey(kind string) bool {
	for _, k := range a.KeyKinds {
		if k == kind {
			return true
		}
	}
	return false
}

var agents = []AgentSpec{
	{ID: AgentZoo, Kind: KindIDE, ReadyPath: "/healthz", KeyKinds: []string{KeyOpenAI, KeyAzure, KeyFoundry},
		DescriptionKey: "recipes.agent.zoo-code.desc", Released: true},
	{ID: AgentCopilot, Kind: KindIDE, ReadyPath: "/healthz", DescriptionKey: "recipes.agent.github-copilot.desc", Released: true},
	{ID: AgentOpenCode, Kind: KindChat, ImageSuffix: "-opencode", ReadyPath: "/global/health", KeyKinds: []string{KeyOpenAI, KeyAzure, KeyFoundry}, MinContext: 32000,
		DescriptionKey: "recipes.agent.opencode.desc", ActionAudit: ActionAuditFull},
	{ID: AgentOpenHands, Kind: KindChat, ImageSuffix: "-openhands", ReadyPath: "/", KeyKinds: []string{KeyOpenAI},
		DescriptionKey: "recipes.agent.openhands.desc", ActionAudit: ActionAuditFiles},
}

// Agent devolve o agente de código pelo identificador.
func Agent(id string) (AgentSpec, bool) {
	for _, a := range agents {
		if a.ID == id {
			return a, true
		}
	}
	return AgentSpec{}, false
}

// Agents lista todos os agentes conhecidos, na ordem em que aparecem para o admin.
func Agents() []AgentSpec { return append([]AgentSpec(nil), agents...) }

func agentReleased(id string) bool {
	a, ok := Agent(id)
	return ok && a.Released
}

// ImageFor devolve a imagem do ambiente da versão: a da própria versão, se houver; senão a imagem padrão do agente da Receita.
// imageFor (opcional) resolve o sufixo do agente na instalação (config.ImageForSuffix); sem ele, o nome é derivado de base.
func (v *Version) ImageFor(base string, imageFor func(suffix string) string) string {
	suffix := ""
	if cfg, err := ParseEditorConfig(v.EditorConfig); err == nil {
		if a, ok := Agent(cfg.Agent); ok {
			suffix = a.ImageSuffix
		}
	}
	if base == "" {
		base = FallbackImage
	}
	def := config.AgentImage(base, suffix)
	if imageFor != nil {
		def = imageFor(suffix)
	}
	return v.ImageOr(def)
}

// SetAgentReleased libera ou retira um agente da escolha do admin (usado quando um portão técnico passa e nos testes).
func SetAgentReleased(id string, released bool) {
	for i := range agents {
		if agents[i].ID == id {
			agents[i].Released = released
		}
	}
}
