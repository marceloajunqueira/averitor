package workspaces

import (
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
)

const proxyAddr = "http://averitor-ai:8090/v1"

func TestOpenCodeViaProxyPointsAtTheProxyWithoutTheRealKeyOrAzureHeaders(t *testing.T) {
	for _, base := range []string{"https://api.openai.com/v1", "https://llm.acme.com/v1", "https://recurso.services.ai.azure.com", "https://x.openai.azure.com"} {
		in := openCodeInput(recipes.ApprovalSafe)
		in.AI.BaseURL = base
		in.APIKey, in.ProxyURL = "avt_credencial-do-proxy", proxyAddr
		files := renderFiles(t, in)
		cfg := string(files["opencode.json"].Data)
		if !strings.Contains(cfg, `"baseURL": "`+proxyAddr+`"`) {
			t.Errorf("%s: o agente deveria apontar para o proxy:\n%s", base, cfg)
		}
		if strings.Contains(cfg, "api-key") || strings.Contains(cfg, base) || strings.Contains(cfg, "azure") {
			t.Errorf("%s: nada do provedor real deve aparecer na configuração:\n%s", base, cfg)
		}
		if got := string(files["ai-key"].Data); got != "avt_credencial-do-proxy" {
			t.Errorf("%s: o arquivo da chave deve ter só a credencial do proxy: %q", base, got)
		}
		// o pacote do agente continua sendo o certo para o provedor real (a OpenAI recusa o pacote compatível nos modelos novos)
		want := "@ai-sdk/openai-compatible"
		if strings.HasPrefix(base, "https://api.openai.com") {
			want = "@ai-sdk/openai"
		}
		if !strings.Contains(cfg, `"npm": "`+want+`"`) {
			t.Errorf("%s: esperava %s", base, want)
		}
	}
}

func TestOpenCodeWithoutProxyIsUnchanged(t *testing.T) {
	in := openCodeInput(recipes.ApprovalSafe)
	in.AI.BaseURL = "https://recurso.services.ai.azure.com"
	direct := string(renderFiles(t, in)["opencode.json"].Data)
	in.ProxyURL = ""
	if again := string(renderFiles(t, in)["opencode.json"].Data); again != direct || !strings.Contains(direct, `"api-key"`) {
		t.Error("sem proxy a configuração deve ser exatamente a de antes")
	}
}

func TestZooViaProxyUsesTheProxyAndNeverAzureMode(t *testing.T) {
	out, err := ZooSettingsVia(aikeys.AI{BaseURL: "https://meu-recurso.openai.azure.com", Model: "gpt-4o"}, "avt_cred", proxyAddr, "pt-BR", "safe", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `"openAiBaseUrl": "`+proxyAddr+`"`) || !strings.Contains(s, `"openAiUseAzure": false`) || !strings.Contains(s, `"openAiApiKey": "avt_cred"`) {
		t.Errorf("Zoo via proxy:\n%s", s)
	}
	if strings.Contains(s, "openai.azure.com") {
		t.Errorf("o endereço real não pode aparecer:\n%s", s)
	}
	direct, _ := ZooSettings(aikeys.AI{BaseURL: "https://meu-recurso.openai.azure.com", Model: "gpt-4o"}, "k", "pt-BR", "safe", "", nil)
	if !strings.Contains(string(direct), `"openAiUseAzure": true`) {
		t.Error("sem proxy o Zoo continua no modo Azure")
	}
}
