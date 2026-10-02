package workspaces

import (
	"strings"
	"testing"

	"github.com/craftero/craftero/internal/aikeys"
)

func TestZooSettingsTurnOnAzureOnlyForAzureAddresses(t *testing.T) {
	azure, err := ZooSettings(aikeys.AI{BaseURL: "https://meu-recurso.openai.azure.com", Model: "gpt-4o"}, "k", "safe", "")
	if err != nil || !strings.Contains(string(azure), `"openAiUseAzure": true`) || !strings.Contains(string(azure), `"openAiBaseUrl": "https://meu-recurso.openai.azure.com"`) {
		t.Fatalf("azure: %v\n%s", err, azure)
	}
	other, err := ZooSettings(aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m"}, "k", "safe", "")
	if err != nil || !strings.Contains(string(other), `"openAiUseAzure": false`) {
		t.Fatalf("outro: %v\n%s", err, other)
	}
}
