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
