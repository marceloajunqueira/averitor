# Contrato: registro de agentes e geradores de configuração

Interno ao backend (`internal/recipes/agents.go` e `internal/workspaces/agentcfg.go`). Define o que um agente precisa
fornecer para ser uma entrada do registro (FR-019). Complementa o contrato de execução em [workspace-runtime.md](workspace-runtime.md).

## Interface

```go
// AgentSpec descreve um agente de código; a tabela é a única fonte do que muda de agente para agente.
type AgentSpec struct {
	ID             string   // valor de editor_config.agent
	Kind           string   // "ide" ou "chat"
	ImageSuffix    string   // acrescentado ao nome da imagem padrão (R3)
	ReadyPath      string   // caminho sondado por _ready dentro do contêiner
	KeyKinds       []string // "openai", "azure", "foundry"
	MinContext     int      // 0 = sem exigência
	DescriptionKey string   // chave de i18n
	ActionAudit    string   // "full" ou "files"
	Released       bool     // falso até os portões técnicos passarem; CRAFTERO_ENABLE_AGENTS libera por instalação
	// Os geradores (Render) ficam em internal/workspaces (agentcfg.go), indexados pelo ID do agente, para não criar
	// ciclo de importação entre recipes e workspaces: RenderAgent(id, RenderInput) ([]AgentFile, error).
}

// RenderInput reúne o que o gerador pode usar; nunca contém o segredo em variável de ambiente.
type RenderInput struct {
	AI        aikeys.AI
	Secret    string // vai só para um arquivo 0600
	Policy    string // "safe" ou "full"
	Lists     string // JSON {allow, deny} da Receita (ver zoo_settings.go)
	Language  string // "pt-BR" ou "en-US"
	Zoo       json.RawMessage
}

type RenderedFile struct {
	Path string // sob /run/craftero/
	Mode os.FileMode
	Data []byte
}
```

## Regras

1. **Identificador estável**: o `ID` é gravado nas versões da Receita; renomear exige migração.
2. **Validação**: `ParseEditorConfig` só aceita `ID` do registro; `zoo` só com `zoo-code` (sem mudança para os atuais).
3. **Fail-closed**: se o gerador não consegue expressar uma regra da política de aprovação, aplica a mais restritiva
   (FR-021); nunca omite a regra.
4. **Segredo**: o gerador devolve o segredo só em `RenderedFile` de modo `0600`; `RenderInput` não é registrado em log.
5. **Idempotência**: o mesmo `RenderInput` produz os mesmos bytes (testável por contrato).
6. **Compatibilidade**: `compat.go` usa `KeyKinds` e `MinContext` antes de ligar (R12).
7. **Auditoria de comandos**: `ActionAudit=full` exige o mecanismo de captura descrito em `research.md`, R13; `files` deve
   aparecer ao admin como lacuna documentada (tela da Receita).

## Testes de contrato (`internal/recipes` e `internal/workspaces`)

- Cada agente do registro: `ParseEditorConfig` aceita; imagem derivada correta; `Render` com `safe` e `full` gera
  os arquivos esperados e nenhum contém o segredo fora do arquivo `0600`.
- A tradução da política: lista `deny` nunca vira permissão; regra sem equivalente vira confirmação.
- `en-US` e `pt-BR`: o apêndice do AGENTS.md traz a instrução de idioma no fim do arquivo.

## Agentes iniciais (resumo)

| ID | Kind | Configuração gerada | Notas |
|---|---|---|---|
| `zoo-code` | ide | `zoo-settings.json` (como hoje, `language` do sistema) | Inalterado |
| `github-copilot` | ide | só `settings.json` do code-server | Inalterado |
| `opencode` | chat | `opencode.json`, `ai-key` | G1, G4, G5, V1, V2 |
| `openhands` | chat | `openhands.toml`, `ai-key` | Só após G2; V3 |
