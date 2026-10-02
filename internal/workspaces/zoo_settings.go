// Package workspaces cuida do ciclo de vida do ambiente de edição: configuração do Zoo Code, montagens,
// bloqueio do editor, janelas com heartbeat, abrir/parar e o desligamento por TTL.
package workspaces

import (
	"encoding/json"
	"fmt"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/recipes"
)

// approvalLists é o campo approval_lists da versão da Receita.
type approvalLists struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
}

// Comandos que a IA pode rodar sem perguntar na política "safe"; o resto pede aprovação da pessoa.
var safeAllowed = []string{
	"git status", "git diff", "git log", "git add", "git commit", "git branch", "ls", "cat", "pwd", "echo", "head", "tail", "wc", "find", "grep", "rg",
	"mkdir", "cp", "mv", "touch", "python", "python3", "pip install", "pip list", "pip freeze", "streamlit", "pkill -f streamlit",
	"node", "npm install", "npm run", "npm test",
}

// Comandos sempre negados na política "safe".
var safeDenied = []string{
	"rm -rf /", "rm -rf ~", "rm -rf *", "git push --force", "git push -f", "git reset --hard", "sudo", "curl | sh", "curl | bash", "wget | sh", "chmod -R 777",
}

// ZooSettings monta o arquivo de importação do Zoo Code (schema herdado do Roo Code) com o modelo de IA da
// organização e a política de aprovação da Receita. O conteúdo tem a chave da IA: só vai para o ambiente
// por arquivo temporário (nunca por variável de ambiente).
func ZooSettings(ai aikeys.AI, apiKey string, policy, listsJSON string) ([]byte, error) {
	if ai.BaseURL == "" || apiKey == "" {
		return nil, fmt.Errorf("o modelo de IA da organização não está configurado")
	}
	var lists approvalLists
	if listsJSON != "" {
		if err := json.Unmarshal([]byte(listsJSON), &lists); err != nil {
			return nil, fmt.Errorf("listas de aprovação inválidas: %w", err)
		}
	}
	const profile = "craftero"
	model := ai.Model
	if model == "" {
		model = "default"
	}
	global := map[string]any{
		"language":                   "pt-BR",
		"autoCondenseContext":        true,
		"autoCondenseContextPercent": 100,
		"maxOpenTabsContext":         20,
		"maxWorkspaceFiles":          200,
		"experiments":                map[string]any{"preventFocusDisruption": true},
	}
	switch policy {
	case recipes.ApprovalFull:
		for k, v := range map[string]any{
			"autoApprovalEnabled": true, "alwaysAllowReadOnly": true, "alwaysAllowReadOnlyOutsideWorkspace": true,
			"alwaysAllowWrite": true, "alwaysAllowWriteOutsideWorkspace": true, "alwaysAllowWriteProtected": true,
			"alwaysAllowExecute": true, "destructiveCommandGuardEnabled": false,
			"allowedCommands": append([]string{"*"}, lists.Allow...), "deniedCommands": lists.Deny,
			"alwaysAllowMcp": true, "alwaysAllowModeSwitch": true, "alwaysAllowSubtasks": true, "alwaysAllowFollowupQuestions": true,
		} {
			global[k] = v
		}
	default: // safe
		allowed := append(append([]string{}, safeAllowed...), lists.Allow...)
		denied := append(append([]string{}, safeDenied...), lists.Deny...)
		for k, v := range map[string]any{
			"autoApprovalEnabled": true, "alwaysAllowReadOnly": true, "alwaysAllowReadOnlyOutsideWorkspace": false,
			"alwaysAllowWrite": true, "alwaysAllowWriteOutsideWorkspace": false, "alwaysAllowWriteProtected": false,
			"alwaysAllowExecute": true, "destructiveCommandGuardEnabled": true,
			"allowedCommands": allowed, "deniedCommands": denied,
			"alwaysAllowMcp": false, "alwaysAllowModeSwitch": true, "alwaysAllowSubtasks": true, "alwaysAllowFollowupQuestions": true,
		} {
			global[k] = v
		}
	}
	doc := map[string]any{
		"providerProfiles": map[string]any{
			"currentApiConfigName": profile,
			"apiConfigs": map[string]any{profile: map[string]any{
				"apiProvider": "openai", "openAiBaseUrl": ai.BaseURL, "openAiApiKey": apiKey, "openAiModelId": model,
				"openAiUseAzure": aikeys.IsAzure(ai.BaseURL), "azureApiVersion": "", "openAiR1FormatEnabled": false, "reasoningEffort": "medium",
				"openAiCustomModelInfo": map[string]any{
					"contextWindow": ai.ContextWindow, "supportsPromptCache": false, "supportsImages": ai.SupportsImages,
					"inputPrice": 0, "outputPrice": 0, "cacheReadsPrice": 0, "cacheWritesPrice": 0,
				},
				"id": profile,
			}},
			"modeApiConfigs": map[string]any{"architect": profile, "code": profile, "ask": profile, "debug": profile, "orchestrator": profile},
		},
		"globalSettings": global,
	}
	return json.MarshalIndent(doc, "", "  ")
}
