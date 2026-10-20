// Package workspaces cuida do ciclo de vida do ambiente de edição: configuração do Zoo Code, montagens,
// bloqueio do editor, janelas com heartbeat, abrir/parar e o desligamento por TTL.
package workspaces

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/i18n"
	"github.com/averitor/averitor/internal/recipes"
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
	// testes com cenários reais: o Chromium do ambiente e as ferramentas de teste
	"pytest", "npx playwright", "npx vitest", "chromium --headless", "chromedriver",
	// leitura da internet (documentação e APIs); as formas que enviam dados estão em safeDenied
	"curl -s", "curl -sL", "curl -sS", "curl -sSL",
}

// Comandos sempre negados na política "safe".
var safeDenied = []string{
	"rm -rf /", "rm -rf ~", "rm -rf *", "git push", "git push --force", "git push -f", "git reset --hard", "sudo", "curl | sh", "curl | bash", "wget | sh", "chmod -R 777",
	// curl que envia dados ou arquivos; só pega as opções logo depois de -s/-sL (opções depois da URL não são vistas)
	"curl -s -X", "curl -s -d", "curl -s --data", "curl -s -F", "curl -s -T", "curl -s --upload-file",
	"curl -sL -X", "curl -sL -d", "curl -sL --data", "curl -sL -F", "curl -sL -T", "curl -sL --upload-file",
}

// ZooTemplate monta o modelo padrão do arquivo de importação do Zoo Code (schema herdado do Roo Code) a partir da
// política de aprovação. Os dados da chave de IA ficam como placeholders ({{ai.apiKey}} e outros), trocados a cada
// ligação do ambiente por RenderZoo.
func ZooTemplate(policy, listsJSON string) (map[string]any, error) {
	var lists approvalLists
	if listsJSON != "" {
		if err := json.Unmarshal([]byte(listsJSON), &lists); err != nil {
			return nil, fmt.Errorf("listas de aprovação inválidas: %w", err)
		}
	}
	const profile = "averitor"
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
			"allowedCommands": append([]string{"*"}, lists.Allow...), "deniedCommands": append([]string{"git push"}, lists.Deny...), // só o botão de publicar envia ao repositório
			"alwaysAllowMcp": true, "alwaysAllowModeSwitch": true, "alwaysAllowSubtasks": true, "alwaysAllowFollowupQuestions": false,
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
			"alwaysAllowMcp": false, "alwaysAllowModeSwitch": true, "alwaysAllowSubtasks": true, "alwaysAllowFollowupQuestions": false,
		} {
			global[k] = v
		}
	}
	return map[string]any{
		"providerProfiles": map[string]any{
			"currentApiConfigName": profile,
			"apiConfigs": map[string]any{profile: map[string]any{
				"apiProvider": "openai", "openAiBaseUrl": "{{ai.baseUrl}}", "openAiApiKey": "{{ai.apiKey}}", "openAiModelId": "{{ai.model}}",
				"openAiUseAzure": "{{ai.isAzure}}", "azureApiVersion": "", "openAiR1FormatEnabled": false, "reasoningEffort": "medium",
				"openAiCustomModelInfo": map[string]any{
					"contextWindow": "{{ai.contextWindow}}", "supportsPromptCache": "{{ai.supportsPromptCache}}", "supportsImages": "{{ai.supportsImages}}",
					"inputPrice": "{{ai.inputPrice}}", "outputPrice": "{{ai.outputPrice}}",
					"cacheReadsPrice": "{{ai.cacheReadsPrice}}", "cacheWritesPrice": "{{ai.cacheWritesPrice}}",
				},
				"id": profile,
			}},
			"modeApiConfigs": map[string]any{"architect": profile, "code": profile, "ask": profile, "debug": profile, "orchestrator": profile},
		},
		"globalSettings": global,
	}, nil
}

// RenderZoo troca os placeholders do modelo pelos dados da chave de IA e devolve o arquivo de importação. O
// conteúdo tem a chave da IA: só vai para o ambiente por arquivo temporário (nunca por variável de ambiente).
// Um valor que é só o placeholder mantém o tipo (número ou booleano); dentro de um texto maior vira texto.
func RenderZoo(tpl any, ai aikeys.AI, apiKey string) ([]byte, error) {
	return renderZoo(tpl, ai, apiKey, "")
}

// renderZoo é o RenderZoo com o endereço do proxy de IA: com ele, o Zoo fala com o proxy (protocolo da OpenAI, sem as
// particularidades do Azure) e a chave da IA do arquivo é a credencial do proxy.
func renderZoo(tpl any, ai aikeys.AI, apiKey, proxyURL string) ([]byte, error) {
	model := ai.Model
	if model == "" {
		model = "default"
	}
	values := map[string]any{
		"ai.apiKey": apiKey, "ai.baseUrl": ai.BaseURL, "ai.model": model, "ai.contextWindow": ai.ContextWindow,
		"ai.supportsImages": ai.SupportsImages, "ai.isAzure": aikeys.IsAzure(ai.BaseURL) && proxyURL == "",
		"ai.inputPrice": ai.InputPrice, "ai.outputPrice": ai.OutputPrice, "ai.cacheReadsPrice": ai.CacheReadsPrice,
		"ai.cacheWritesPrice": ai.CacheWritesPrice, "ai.supportsPromptCache": ai.SupportsPromptCache,
	}
	if proxyURL != "" {
		values["ai.baseUrl"] = proxyURL
	}
	value := func(name string) any { return values[name] }
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if name, ok := recipes.PlaceholderName(x); ok {
				return value(name)
			}
			if strings.Contains(x, "{{") {
				return recipes.ReplacePlaceholders(x, value)
			}
			return x
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, e := range x {
				out[k] = walk(e)
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = walk(e)
			}
			return out
		}
		return v
	}
	return json.MarshalIndent(walk(tpl), "", "  ")
}

// ZooSettings monta o arquivo de importação do Zoo Code: o modelo personalizado da Receita (custom, se houver) ou o
// padrão da política de aprovação (no idioma lang do Averitor), com a chave de IA do app.
func ZooSettings(ai aikeys.AI, apiKey, lang, policy, listsJSON string, custom json.RawMessage) ([]byte, error) {
	return ZooSettingsVia(ai, apiKey, "", lang, policy, listsJSON, custom)
}

// ZooSettingsVia é o ZooSettings falando com o proxy de IA (proxyURL) em vez do provedor; apiKey é a credencial do proxy.
func ZooSettingsVia(ai aikeys.AI, apiKey, proxyURL, lang, policy, listsJSON string, custom json.RawMessage) ([]byte, error) {
	if ai.BaseURL == "" || apiKey == "" {
		return nil, fmt.Errorf("o modelo de IA da organização não está configurado")
	}
	if len(custom) > 0 {
		var tpl any
		if err := json.Unmarshal(custom, &tpl); err != nil {
			return nil, fmt.Errorf("JSON do Zoo Code inválido: %w", err)
		}
		return renderZoo(tpl, ai, apiKey, proxyURL)
	}
	tpl, err := ZooTemplate(policy, listsJSON)
	if err != nil {
		return nil, err
	}
	tpl["globalSettings"].(map[string]any)["language"] = ZooLanguage(lang)
	return renderZoo(tpl, ai, apiKey, proxyURL)
}

// ZooLanguage converte o idioma do Averitor para o código de idioma do Zoo Code.
func ZooLanguage(lang string) string {
	if lang == i18n.ENUS {
		return "en"
	}
	return "pt-BR"
}
