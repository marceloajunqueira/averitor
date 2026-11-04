package workspaces

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
)

func openCodeInput(policy string) RenderInput {
	return RenderInput{
		AI:     aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "gpt-4o", ContextWindow: 128000},
		APIKey: "sk-super-secreta", Policy: policy, Language: "pt-BR", AppName: "orcamento",
		ListsJSON: `{"allow":["make test"],"deny":["git push --force","make deploy"]}`,
	}
}

func renderFiles(t *testing.T, in RenderInput) map[string]AgentFile {
	t.Helper()
	files, err := RenderAgent(recipes.AgentOpenCode, in)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]AgentFile{}
	for _, f := range files {
		out[f.Name] = f
	}
	return out
}

func TestOpenCodeUsesTheOpenAIProviderOnlyForOpenAI(t *testing.T) {
	for addr, want := range map[string]string{
		"https://api.openai.com/v1": "@ai-sdk/openai",
		"https://llm.acme.com/v1":   "@ai-sdk/openai-compatible",
	} {
		in := openCodeInput(recipes.ApprovalSafe)
		in.AI.BaseURL = addr
		cfg := string(renderFiles(t, in)["opencode.json"].Data)
		if !strings.Contains(cfg, `"npm": "`+want+`"`) {
			t.Errorf("%s: esperava %s em:\n%s", addr, want, cfg)
		}
	}
}

func TestOpenCodeUsesTheAzureV1Address(t *testing.T) {
	in := openCodeInput(recipes.ApprovalSafe)
	in.AI.BaseURL = "https://recurso.services.ai.azure.com"
	cfg := string(renderFiles(t, in)["opencode.json"].Data)
	for _, want := range []string{`"baseURL": "https://recurso.services.ai.azure.com/openai/v1"`, `"api-key": "{file:/run/averitor/ai-key}"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("faltou %s em:\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, "sk-super-secreta") {
		t.Error("a chave não pode ir no JSON")
	}
}

func TestOpenCodeConfigSafeAndFull(t *testing.T) {
	for _, policy := range []string{recipes.ApprovalSafe, recipes.ApprovalFull} {
		files := renderFiles(t, openCodeInput(policy))
		cfgFile, key := files["opencode.json"], files["ai-key"]
		var cfg map[string]any
		if err := json.Unmarshal(cfgFile.Data, &cfg); err != nil {
			t.Fatalf("%s: JSON inválido: %v", policy, err)
		}
		if cfg["autoupdate"] != false || cfg["share"] != "disabled" || cfg["theme"] == "" || cfg["model"] != "averitor/gpt-4o" {
			t.Errorf("%s: cfg = %v", policy, cfg)
		}
		opts := cfg["provider"].(map[string]any)["averitor"].(map[string]any)["options"].(map[string]any)
		if opts["baseURL"] != "https://llm.acme.com/v1" || opts["apiKey"] != "{file:"+AIKeyPath+"}" {
			t.Errorf("%s: options = %v", policy, opts)
		}
		if bytes.Contains(cfgFile.Data, []byte("sk-super-secreta")) {
			t.Errorf("%s: o segredo não pode ir em opencode.json", policy)
		}
		if string(key.Data) != "sk-super-secreta" || key.Mode != 0o600 || cfgFile.Mode != 0o644 {
			t.Errorf("%s: modos = %v %v", policy, key.Mode, cfgFile.Mode)
		}
	}
}

func TestOpenCodePermissionsFollowThePolicy(t *testing.T) {
	bash := func(policy string) map[string]string {
		var cfg struct {
			Permission struct {
				Bash map[string]string `json:"bash"`
			} `json:"permission"`
		}
		if err := json.Unmarshal(renderFiles(t, openCodeInput(policy))["opencode.json"].Data, &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg.Permission.Bash
	}
	safe, full := bash(recipes.ApprovalSafe), bash(recipes.ApprovalFull)
	if safe["*"] != "ask" || safe["git status"] != "allow" || safe["git commit"] != "allow" || safe["git commit *"] != "allow" || safe["make test *"] != "allow" {
		t.Errorf("safe = %v", safe)
	}
	if full["*"] != "allow" || full["git status"] != "" {
		t.Errorf("full = %v", full)
	}
	for _, c := range []string{"pytest", "npx playwright", "npx vitest", "chromium --headless", "npm test"} {
		if safe[c] != "allow" || safe[c+" *"] != "allow" {
			t.Errorf("safe: %q deveria rodar sem pedir aprovação (testes com cenários reais)", c)
		}
	}
	for name, rules := range map[string]map[string]string{"safe": safe, "full": full} {
		if rules["git push"] != "deny" || rules["git push *"] != "deny" {
			t.Errorf("%s: a IA não pode enviar ao repositório: %v", name, rules)
		}
		if rules["make deploy"] != "deny" || rules["git push --force"] != "deny" || rules["*/run/averitor/*"] != "deny" {
			t.Errorf("%s: a lista deny não virou negação: %v", name, rules)
		}
		for pattern, action := range rules {
			if action == "allow" && (pattern == "make deploy" || strings.HasPrefix(pattern, "make deploy ")) {
				t.Errorf("%s: deny virou permissão: %s", name, pattern)
			}
		}
	}
}

func TestOpenCodeFullPolicyNeverAsks(t *testing.T) {
	for policy, wantLoop := range map[string]string{recipes.ApprovalFull: "allow", recipes.ApprovalSafe: ""} {
		var cfg struct {
			Permission map[string]json.RawMessage `json:"permission"`
		}
		if err := json.Unmarshal(renderFiles(t, openCodeInput(policy))["opencode.json"].Data, &cfg); err != nil {
			t.Fatal(err)
		}
		var loop string
		if raw, ok := cfg.Permission["doom_loop"]; ok {
			_ = json.Unmarshal(raw, &loop)
		}
		if loop != wantLoop {
			t.Errorf("%s: doom_loop = %q, quero %q", policy, loop, wantLoop)
		}
		if strings.Contains(string(cfg.Permission["bash"]), `"ask"`) != (policy == recipes.ApprovalSafe) {
			t.Errorf("%s: regras de bash com \"ask\" inesperadas", policy)
		}
	}
}

func TestOpenCodeDenyComesLastAndOutputIsDeterministic(t *testing.T) {
	in := openCodeInput(recipes.ApprovalSafe)
	a, b := renderFiles(t, in)["opencode.json"].Data, renderFiles(t, in)["opencode.json"].Data
	if !bytes.Equal(a, b) {
		t.Fatal("o mesmo RenderInput precisa gerar os mesmos bytes")
	}
	// a última regra que casa vence: toda negação vem depois de qualquer permissão
	text := string(a)
	start := strings.Index(text, `"bash"`)
	block := text[start : start+strings.Index(text[start:], "}")]
	if strings.LastIndex(block, `": "allow"`) > strings.Index(block, `"make deploy": "deny"`) {
		t.Error("as negações precisam vir depois das permissões")
	}
}

func TestRenderAgentErrors(t *testing.T) {
	if _, err := RenderAgent("zoo-code", openCodeInput("safe")); err == nil {
		t.Error("agente sem gerador deveria falhar")
	}
	in := openCodeInput("safe")
	in.APIKey = ""
	if _, err := RenderAgent(recipes.AgentOpenCode, in); err == nil {
		t.Error("sem chave deveria falhar")
	}
	in = openCodeInput("safe")
	in.ListsJSON = "{"
	if _, err := RenderAgent(recipes.AgentOpenCode, in); err == nil {
		t.Error("listas inválidas deveriam falhar")
	}
}

func openCodeModel(t *testing.T, in RenderInput) map[string]any {
	t.Helper()
	var cfg struct {
		Provider map[string]struct {
			Models map[string]map[string]any `json:"models"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(renderFiles(t, in)["opencode.json"].Data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.Provider["averitor"].Models[in.AI.Model]
}

func TestOpenCodeModelDeclaresImagesAndPricesWhenTheKeyHasThem(t *testing.T) {
	in := openCodeInput(recipes.ApprovalSafe)
	in.AI = aikeys.AI{BaseURL: "https://api.fireworks.ai/inference/v1", Model: "qwen3-vl", ContextWindow: 128000, SupportsImages: true,
		InputPrice: 0.22, OutputPrice: 0.88, CacheReadsPrice: 0.11, CacheWritesPrice: 0.3, SupportsPromptCache: true}
	m := openCodeModel(t, in)
	if m["attachment"] != true {
		t.Errorf("attachment = %v", m["attachment"])
	}
	mod := m["modalities"].(map[string]any)
	if got := mod["input"].([]any); len(got) != 2 || got[0] != "text" || got[1] != "image" {
		t.Errorf("entrada = %v", got)
	}
	if got := mod["output"].([]any); len(got) != 1 || got[0] != "text" {
		t.Errorf("saída = %v", got)
	}
	cost := m["cost"].(map[string]any)
	if cost["input"] != 0.22 || cost["output"] != 0.88 || cost["cache_read"] != 0.11 || cost["cache_write"] != 0.3 {
		t.Errorf("custo = %v", cost)
	}
}

func TestOpenCodeModelOmitsWhatTheKeyDoesNotDeclare(t *testing.T) {
	in := openCodeInput(recipes.ApprovalSafe) // sem imagens e sem preços
	m := openCodeModel(t, in)
	for _, k := range []string{"attachment", "modalities", "cost"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s não deveria aparecer para uma chave sem imagens nem preços: %v", k, m)
		}
	}
	// sem preço de cache e sem a marcação de cache, nada de campos de cache
	in.AI.InputPrice, in.AI.OutputPrice = 1, 4
	cost := openCodeModel(t, in)["cost"].(map[string]any)
	if cost["input"] != 1.0 || cost["output"] != 4.0 || cost["cache_read"] != nil || cost["cache_write"] != nil {
		t.Errorf("custo sem cache = %v", cost)
	}
	// cache automático do provedor: o preço de leitura vale mesmo sem a marcação de cache (que só faz o editor marcar o pedido)
	in.AI.CacheReadsPrice = 0.5
	cost = openCodeModel(t, in)["cost"].(map[string]any)
	if cost["cache_read"] != 0.5 || cost["cache_write"] != nil {
		t.Errorf("cache automático = %v", cost)
	}
	// só imagens, sem preço
	in.AI.InputPrice, in.AI.OutputPrice, in.AI.SupportsImages = 0, 0, true
	m = openCodeModel(t, in)
	if m["attachment"] != true || m["cost"] != nil {
		t.Errorf("só imagens = %v", m)
	}
}
