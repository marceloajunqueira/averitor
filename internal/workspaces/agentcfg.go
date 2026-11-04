package workspaces

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
)

// Caminhos dos arquivos dos agentes de conversa dentro do contêiner.
const (
	AIKeyPath         = "/run/averitor/ai-key"
	OpenCodeConfigDir = "/run/averitor"
	OpenCodeConfig    = "/run/averitor/opencode.json"
)

// RenderInput é tudo de que o gerador de configuração de um agente precisa; o mesmo conteúdo gera os mesmos bytes.
type RenderInput struct {
	AI         aikeys.AI
	APIKey     string
	Policy     string // recipes.ApprovalSafe ou recipes.ApprovalFull
	ListsJSON  string // approval_lists da versão da Receita
	Language   string
	AppName    string
	ProjectDir string
	// ProxyURL, quando preenchido, é o endereço do proxy de IA (http://averitor-ai:8090/v1): o agente fala com ele usando a
	// credencial do proxy em APIKey, e a chave real nunca entra no ambiente. O tipo de pacote do agente continua vindo do
	// endereço real do modelo (AI.BaseURL), porque cada provedor tem o seu jeito.
	ProxyURL string
}

// AgentFile é um arquivo que o Averitor entrega ao ambiente em /run/averitor/.
type AgentFile struct {
	Name string
	Data []byte
	Mode os.FileMode
}

// Renderer gera os arquivos de configuração de um agente de conversa.
type Renderer func(RenderInput) ([]AgentFile, error)

// renderers é indexado pelo ID do agente (o registro está em recipes.Agents).
var renderers = map[string]Renderer{
	recipes.AgentOpenCode: renderOpenCode,
}

// RenderAgent gera os arquivos do agente de conversa; agentes sem gerador devolvem erro.
func RenderAgent(agentID string, in RenderInput) ([]AgentFile, error) {
	r, ok := renderers[agentID]
	if !ok {
		return nil, fmt.Errorf("o agente %q não tem gerador de configuração", agentID)
	}
	if in.AI.BaseURL == "" || in.APIKey == "" {
		return nil, fmt.Errorf("o modelo de IA da organização não está configurado")
	}
	return r(in)
}

// kv e ordered mantêm a ordem das regras: no OpenCode a última regra que casa vence, então a ordem é parte do significado.
type kv struct {
	K string
	V any
}
type ordered []kv

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.K)
		v, err := json.Marshal(e.V)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// commandRules devolve as regras de comando do OpenCode: padrão geral, liberados e, por último, negados (a lista deny nunca libera nada).
func commandRules(policy string, lists approvalLists) ordered {
	rules := ordered{}
	seen := map[string]bool{}
	add := func(pattern, action string) {
		if seen[pattern+"\x00"+action] {
			return
		}
		seen[pattern+"\x00"+action] = true
		rules = append(rules, kv{pattern, action})
	}
	var allow []string
	if policy == recipes.ApprovalFull {
		add("*", "allow")
	} else {
		add("*", "ask")
		allow = append(append([]string{}, safeAllowed...), lists.Allow...)
	}
	for _, c := range sortedUnique(allow) {
		add(c, "allow")
		add(c+" *", "allow")
	}
	deny := append(append([]string{}, safeDenied...), lists.Deny...)
	if policy == recipes.ApprovalFull {
		deny = append([]string{}, lists.Deny...)
	}
	// só o botão de publicar envia ao repositório; a IA apenas faz commits locais
	deny = append(deny, "git push", "git push *", "*/run/averitor/*", "*/run/averitor")
	for _, c := range sortedUnique(deny) {
		add(c, "deny")
	}
	return rules
}

func sortedUnique(in []string) []string {
	set := map[string]bool{}
	for _, s := range in {
		if s != "" {
			set[s] = true
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func renderOpenCode(in RenderInput) ([]AgentFile, error) {
	var lists approvalLists
	if in.ListsJSON != "" {
		if err := json.Unmarshal([]byte(in.ListsJSON), &lists); err != nil {
			return nil, fmt.Errorf("listas de aprovação inválidas: %w", err)
		}
	}
	model := in.AI.Model
	if model == "" {
		model = "default"
	}
	modelCfg := ordered{{"name", model}}
	if in.AI.ContextWindow > 0 {
		out := 8192
		if in.AI.ContextWindow < 32000 {
			out = in.AI.ContextWindow / 4
		}
		modelCfg = append(modelCfg, kv{"limit", ordered{{"context", in.AI.ContextWindow}, {"output", out}}})
	}
	// Sem estes campos o OpenCode trata o modelo como só de texto e sem preço: ele recusa anexar imagens e mostra o custo da sessão
	// em zero, por mais que a chave de IA declare suporte a imagens e tenha preços (o Zoo Code já recebia os dois).
	if in.AI.SupportsImages {
		modelCfg = append(modelCfg, kv{"attachment", true}, kv{"modalities", ordered{{"input", []string{"text", "image"}}, {"output", []string{"text"}}}})
	}
	if in.AI.InputPrice > 0 || in.AI.OutputPrice > 0 {
		cost := ordered{{"input", in.AI.InputPrice}, {"output", in.AI.OutputPrice}} // dólares por milhão de tokens, como no cadastro
		// O preço de leitura vale também para cache automático do provedor (a marcação SupportsPromptCache é outra coisa).
		if in.AI.CacheReadsPrice > 0 {
			cost = append(cost, kv{"cache_read", in.AI.CacheReadsPrice})
		}
		if in.AI.SupportsPromptCache {
			cost = append(cost, kv{"cache_write", in.AI.CacheWritesPrice})
		}
		modelCfg = append(modelCfg, kv{"cost", cost})
	}
	const provider = "averitor"
	// Na OpenAI o pacote compatível envia max_tokens, que os modelos novos recusam; o pacote da OpenAI usa a API certa para eles.
	npm := "@ai-sdk/openai-compatible"
	if aikeys.IsOpenAI(in.AI.BaseURL) {
		npm = "@ai-sdk/openai"
	}
	// O cadastro guarda só o endereço do recurso Azure; a API compatível com a OpenAI fica em /openai/v1.
	options := ordered{{"baseURL", in.AI.BaseURL}, {"apiKey", "{file:" + AIKeyPath + "}"}}
	if aikeys.IsAzure(in.AI.BaseURL) {
		options = ordered{{"baseURL", aikeys.AzureV1URL(in.AI.BaseURL)}, {"apiKey", "{file:" + AIKeyPath + "}"},
			{"headers", ordered{{"api-key", "{file:" + AIKeyPath + "}"}}}}
	}
	if in.ProxyURL != "" {
		// o proxy fala o protocolo da OpenAI e troca a credencial pela chave real; os cabeçalhos do Azure não valem aqui
		options = ordered{{"baseURL", in.ProxyURL}, {"apiKey", "{file:" + AIKeyPath + "}"}}
	}
	// A regra de leitura nega /run/averitor/*, onde ficam a chave da IA e a chave de implantação (a ordem importa: a última vence).
	perm := ordered{
		{"edit", "allow"},
		{"bash", commandRules(in.Policy, lists)},
		{"read", ordered{{"*", "allow"}, {"/run/averitor/*", "deny"}}},
		{"webfetch", "allow"}, // só lê páginas; enviar dados continua passando pelo bash, que segue a política
		{"external_directory", "deny"},
	}
	if in.Policy == recipes.ApprovalFull {
		// por padrão o OpenCode ainda pergunta quando repete a mesma chamada 3 vezes; no modo automático total nada pergunta
		perm = append(perm, kv{"doom_loop", "allow"})
	}
	cfg := ordered{
		{"autoupdate", false},
		{"share", "disabled"},
		{"theme", "opencode"}, // tema escuro (FR-027); a interface web também é fixada no escuro pelo proxy
		{"model", provider + "/" + model},
		{"provider", ordered{{provider, ordered{
			{"npm", npm},
			{"name", "Averitor"},
			{"options", options},
			{"models", ordered{{model, modelCfg}}},
		}}}},
		{"permission", perm},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return []AgentFile{
		{Name: "opencode.json", Data: append(raw, '\n'), Mode: 0o644},
		{Name: "ai-key", Data: []byte(in.APIKey), Mode: 0o600},
	}, nil
}
