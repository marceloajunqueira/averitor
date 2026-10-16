# Modelo de dados: Novos agentes de código (OpenCode e OpenHands)

Mudanças mínimas: **uma coluna**, **um campo de configuração** e as entidades que só existem em código (registro de agentes)
ou em arquivos do ambiente. Nenhuma tabela nova. Todo dado continua com `org_id` (Princípio VII).

## Entidades

### Agente de código (somente código: `internal/recipes/agents.go`)

| Campo | Tipo | Descrição |
|---|---|---|
| `id` | texto | `zoo-code`, `github-copilot`, `opencode`, `openhands`; é o valor de `editor_config.agent` |
| `kind` | `ide` ou `chat` | `ide`: o ambiente abre o code-server; `chat`: abre só a interface do agente (FR-002) |
| `imageSuffix` | texto | Sufixo do nome da imagem padrão (`""`, `-opencode`, `-openhands`); ver `research.md`, R3 |
| `readyPath` | texto | Caminho que o proxy sonda em `_ready` (`/healthz` no code-server; o do agente no `chat`) |
| `keyKinds` | conjunto | Tipos de chave aceitos: `openai`, `azure`, `foundry`; o tipo da chave do app vem de `aikeys.Kind(baseURL)` (`foundry`: sufixo `.services.ai.azure.com`; `azure`: `.openai.azure.com` e `.cognitiveservices.azure.com`; `openai`: os demais) |
| `minContext` | inteiro | Janela de contexto mínima da chave (0 = não exige) |
| `descriptionKey` | texto | Chave de i18n da descrição mostrada ao admin (FR-001) |
| `actionAudit` | `full`, `files` | Se os comandos são capturados (`full`) ou só os arquivos alterados (`files`); lacuna visível ao admin (FR-024) |
| `render` | função | Gera os arquivos de `/run/averitor/` a partir da chave, da política e do idioma |

Registro inicial:

| `id` | `kind` | `imageSuffix` | `keyKinds` | `actionAudit` |
|---|---|---|---|---|
| `zoo-code` | `ide` | vazio | todos (como hoje) | não se aplica (inalterado) |
| `github-copilot` | `ide` | vazio | não usa a chave do app | não se aplica |
| `opencode` | `chat` | `-opencode` | `openai` e, após G5, `azure`/`foundry` | `full` só se V1 confirmar a captura confiável de comandos; senão `files` |
| `openhands` | `chat` | `-openhands` | `openai` e, após G5, `azure`/`foundry` | `files` até V3 |

### Versão da Receita (`recipe_versions`, existente)

| Coluna | Mudança | Regras |
|---|---|---|
| `editor_config` (JSON) | `agent` passa a aceitar `opencode` e `openhands` | Valor desconhecido → `recipe.invalid`; `settings` do code-server é ignorado nos agentes `chat`; `zoo` só vale com `zoo-code` |
| `start_command` | **Passa a ser usado** (existia sem uso): comando de início do app para a prévia | Até 1024 caracteres, sem quebra de linha; aceita `{{preview.port}}` e `{{preview.basePath}}`; vazio = a prévia fica `unconfigured` |
| `preview_port` | **Nova**: `INTEGER NOT NULL DEFAULT 0` | `0` ou entre 1024 e 65535, diferente de 13337; obrigatória quando `start_command` não é vazio |
| `image` | Sem mudança de coluna | Vazio segue a imagem do agente (R3); preenchido substitui |

**Migração `0014_agents_preview.sql`**: acrescenta `preview_port`; nas versões das Receitas chamadas `Padrão`
(`internal/recipes/default.Name`) que ainda têm `start_command` vazio, define o comando do Streamlit e `preview_port = 8501`
(Receitas personalizadas não são tocadas, FR-023). A migração não altera `agents_md` nem `editor_config`.

### Configurações da organização (`org_settings`, chave `general`, JSON existente)

| Campo | Tipo | Regras |
|---|---|---|
| `language` | `pt-BR` ou `en-US` | Padrão `pt-BR` (ausente no JSON antigo = `pt-BR`, sem migração); só o admin altera; troca gera `settings.language` |

### Respostas de API alteradas (sem tabela)

- `Me`: ganha `language`.
- `OpenResult`: ganha `agent`, `ui` (`ide`|`chat`) e `preview` (booleano: a Receita define como iniciar o app).
- `Version` (API de Receitas): ganha `previewPort`; `startCommand` já existe.

## Arquivos do ambiente (persistentes em `/home/averitor`, ou montados somente leitura)

| Caminho | Quem escreve | Conteúdo | Observação |
|---|---|---|---|
| `/run/averitor/ai-key` | Averitor, ao ligar | Chave de IA do app | `0600`, só os agentes `chat`; nunca em variável (FR-006) |
| `/run/averitor/opencode.json` | Averitor, ao ligar | Provedor, modelo, permissões da política, `autoupdate=false`, `share=disabled` | Somente leitura |
| `/run/averitor/openhands.toml` | Averitor, ao ligar | Modelo, modo de confirmação (após V3) | Somente leitura |
| `/run/averitor/zoo-settings.json` | Averitor, ao ligar | Como hoje, com `language` do sistema | Só `zoo-code` |
| `~/{app}/AGENTS.md` | Averitor, ao ligar | Texto da Receita + apêndice da plataforma | Somente leitura, fora do commit (FR-007) |
| `~/.averitor/preview.log`, `preview.pid` | Averitor (exec) | Saída e PID do app da prévia | Evita segunda instância (FR-023) |
| `~/.averitor/last-publication-error.txt` | Averitor (exec) | Trecho do erro da publicação, já mascarado | Lido pela IA a cada mensagem da pessoa (R10); apagado quando uma publicação seguinte dá certo; sincronizado também ao ligar o ambiente |
| `~/.averitor/last-save.txt` | Averitor (exec) | Resultado do último "Salvar": `pushed`, `conflict` ou `unreachable`, sem conteúdo de arquivos | Lido pela IA a cada mensagem da pessoa, para oferecer a mesclagem (R9) |
| `~/.averitor/agent-notice.txt` | Entrypoint do agente | Código `state_reset`: o estado gravado não pôde ser lido pela nova versão (o estado foi movido para `*.bak`) | Devolvido como `notice` em `GET .../changes` e traduzido na barra (`agent.notice.state_reset`) |
| `~/.averitor/agent-actions.jsonl` | Plugin do agente | Comandos executados (hora, código de saída) | Lido e limpo pelo Averitor ao fechar a janela |

**Estado de cada agente** (FR-010, FR-015), em pastas separadas, que a troca de agente nunca apaga:

| Agente | Pastas |
|---|---|
| `zoo-code` e `github-copilot` | `~/.local/share/code-server` (como hoje) |
| `opencode` | `~/.local/share/opencode`, `~/.config/opencode` |
| `openhands` | `~/.openhands` |

## Auditoria (entradas novas em `audit_log`, ação por domínio como `repo.push`)

| Ação | Alvo | Detalhes (sem segredos; o `Recorder` já mascara chaves sensíveis) |
|---|---|---|
| `app.recipe` (existente) | app | passa a incluir `fromAgent`, `toAgent`, `fromVersion`, `toVersion` |
| `settings.language` | organização | `from`, `to` |
| `workspace.save` | app | `files` (contagem e caminhos), `result` (`pushed`, `conflict`, `nothing`, `unreachable`) |
| `agent.changes` | app | `agent`, `files` (caminhos, sem conteúdo), pessoa que usava o ambiente |
| `agent.action` | app | `agent`, `command` (já filtrado), `exitCode`, hora; só quando o agente permite captura |
| `workspace.preview` | app | `result` (`started`, `already_running`, `unconfigured`, `failed`) |

A conversa com a IA **não** é lida nem gravada (FR-024).

## Alertas (existente `internal/alerts`)

| Tipo | Quando | Parâmetros |
|---|---|---|
| `agent.incompatible` | A abertura foi bloqueada por chave incompatível (R12) | `appId`, `agent`, `reason` |
| `agent.start_failed` | O agente não ficou pronto no prazo ou a imagem não foi baixada | `appId`, `agent` |

## Estados

**Prévia do app** (por ambiente, em memória e sondada; não é persistida):

```text
unconfigured --(Receita sem comando e app parado)--> [orientar a pessoa]
stopped --(POST preview)--> starting --(porta abre)--> running
starting --(prazo de 60 s)--> failed --(POST preview)--> starting
running --(ambiente desligado)--> stopped
```

**Salvar no repositório** (por clique, sem estado persistente): `nothing` (sem mudanças) | `pushed` | `conflict`
(trabalho preservado no commit local, a pessoa pede à IA para mesclar e repete) | `unreachable`.

**Agente no ambiente** (derivado do `workspaces.state` existente): `starting` → `ready` quando `_ready` responde `200`;
`blocked` (incompatível, nunca liga) é um resultado de `Open`, não um estado do ambiente.
