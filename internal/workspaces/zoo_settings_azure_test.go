package workspaces

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/craftero/craftero/internal/aikeys"
)

func TestZooSettingsTurnOnAzureOnlyForAzureAddresses(t *testing.T) {
	azure, err := ZooSettings(aikeys.AI{BaseURL: "https://meu-recurso.openai.azure.com", Model: "gpt-4o"}, "k", "pt-BR", "safe", "", nil)
	if err != nil || !strings.Contains(string(azure), `"openAiUseAzure": true`) || !strings.Contains(string(azure), `"openAiBaseUrl": "https://meu-recurso.openai.azure.com"`) {
		t.Fatalf("azure: %v\n%s", err, azure)
	}
	other, err := ZooSettings(aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m"}, "k", "pt-BR", "safe", "", nil)
	if err != nil || !strings.Contains(string(other), `"openAiUseAzure": false`) {
		t.Fatalf("outro: %v\n%s", err, other)
	}
}

func TestZooSettingsRendersACustomTemplateWithTypedPlaceholders(t *testing.T) {
	custom := json.RawMessage(`{"globalSettings":{"language":"en","autoApprovalEnabled":false},
		"profile":{"openAiApiKey":"{{ai.apiKey}}","openAiModelId":"{{ ai.model }}","note":"modelo {{ai.model}} em {{ai.baseUrl}}",
		"contextWindow":"{{ai.contextWindow}}","supportsImages":"{{ai.supportsImages}}","openAiUseAzure":"{{ai.isAzure}}"}}`)
	out, err := ZooSettings(aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m", ContextWindow: 64000, SupportsImages: true}, "sk-1", "pt-BR", "full", "", custom)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		GlobalSettings map[string]any `json:"globalSettings"`
		Profile        map[string]any `json:"profile"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	p := doc.Profile
	if doc.GlobalSettings["language"] != "en" || doc.GlobalSettings["autoApprovalEnabled"] != false {
		t.Fatalf("o modelo personalizado deve valer no lugar do padrão: %s", out)
	}
	if p["openAiApiKey"] != "sk-1" || p["openAiModelId"] != "m" || p["note"] != "modelo m em https://llm.acme.com/v1" ||
		p["contextWindow"] != float64(64000) || p["supportsImages"] != true || p["openAiUseAzure"] != false {
		t.Fatalf("placeholders: %s", out)
	}
	if strings.Contains(string(out), "{{") {
		t.Fatalf("sobrou placeholder: %s", out)
	}
}

func TestZooTemplateKeepsThePolicyAndOnlyPlaceholdersForTheKey(t *testing.T) {
	tpl, err := ZooTemplate("full", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(tpl)
	s := string(raw)
	for _, want := range []string{`"{{ai.apiKey}}"`, `"{{ai.baseUrl}}"`, `"{{ai.model}}"`, `"destructiveCommandGuardEnabled":false`} {
		if !strings.Contains(s, want) {
			t.Errorf("modelo sem %s: %s", want, s)
		}
	}
}

func TestZooSettingsCarriesPricesAndPromptCacheFromTheKey(t *testing.T) {
	out, err := ZooSettings(aikeys.AI{
		BaseURL: "https://llm.acme.com/v1", Model: "m", ContextWindow: 64000,
		InputPrice: 3, OutputPrice: 15, CacheReadsPrice: 0.3, CacheWritesPrice: 3.75, SupportsPromptCache: true,
	}, "sk-1", "pt-BR", "safe", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		ProviderProfiles struct {
			APIConfigs map[string]struct {
				Info map[string]any `json:"openAiCustomModelInfo"`
			} `json:"apiConfigs"`
		} `json:"providerProfiles"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	info := doc.ProviderProfiles.APIConfigs["craftero"].Info
	if info["inputPrice"] != float64(3) || info["outputPrice"] != float64(15) || info["cacheReadsPrice"] != 0.3 ||
		info["cacheWritesPrice"] != 3.75 || info["supportsPromptCache"] != true {
		t.Fatalf("custo e prompt cache: %v", info)
	}
}

// Com a aprovação automática das perguntas, o Zoo Code segue sozinho se a pessoa não responde em 60 s.
func TestZooTemplateNeverAutoAnswersFollowupQuestions(t *testing.T) {
	for _, policy := range []string{"safe", "full"} {
		tpl, err := ZooTemplate(policy, "")
		if err != nil {
			t.Fatal(err)
		}
		g := tpl["globalSettings"].(map[string]any)
		if g["alwaysAllowFollowupQuestions"] != false {
			t.Errorf("%s: alwaysAllowFollowupQuestions = %v", policy, g["alwaysAllowFollowupQuestions"])
		}
	}
}
