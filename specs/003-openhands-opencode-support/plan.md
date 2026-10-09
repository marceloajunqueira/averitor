# Implementation Plan: Novos agentes de código (OpenCode e OpenHands) nas Receitas

**Branch**: `003-openhands-opencode-support` | **Date**: 2026-10-09 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/003-openhands-opencode-support/spec.md`

## Summary

O admin passa a escolher, na Receita, **OpenCode** e **OpenHands** ao lado de Zoo Code e GitHub Copilot. Os dois novos
abrem só com a própria interface de conversa (sem code-server), dentro da mesma moldura do Craftero, cuja barra fina ganha
os botões "Ver o app" e "Salvar no repositório" e o aviso de publicação. A abordagem, detalhada em
[research.md](research.md), tem seis partes:

- **Registro de agentes** (`internal/recipes/agents.go`): substitui o `switch` de `ParseEditorConfig` por uma tabela com o
  tipo de interface (`ide` ou `chat`), a imagem padrão, a verificação de pronto, as chaves de IA aceitas e o gerador de
  configuração. Adicionar um agente passa a ser uma entrada na tabela mais uma imagem (FR-019).
- **Contrato de execução estável**: toda imagem, de qualquer agente, serve a interface em `:13337` e entrega os mesmos
  arquivos de configuração em `/run/craftero/`. O proxy `/w/{slug}/` e o `Addr(appID)` não mudam de porta; a prontidão
  passa a ser uma rota do próprio proxy (`_ready`), que sonda o caminho certo de cada agente.
- **Uma imagem por agente** (`craftero-workspace`, `-opencode`, `-openhands`), escolhida pelo agente quando a Receita não
  define imagem (FR-012), com o preparo comum do repositório extraído para um script compartilhado.
- **Barra do Craftero com ações no ambiente** (`workspaces.Actions`): "Salvar" faz `git add/commit/fetch/push` (sem mesclagem automática) pelo `exec`
  do contêiner com a identidade de quem usa; "Ver o app" abre uma página do Craftero que inicia o app com o comando da
  Receita e leva a uma rota `/w/{slug}/preview/` do mesmo proxy, isolada por `Content-Security-Policy: sandbox` sem
  `allow-same-origin` (FR-022, FR-023).
- **Idioma do sistema** (`settings.Language`, `pt-BR` e `en-US`): troca o `CRAFTERO_LOCALE` fixo e o `pt-BR` fixo do Zoo
  Code, entra no `GET /api/v1/me` e ganha o catálogo `en-US.json` (FR-017, FR-025).
- **Auditoria e governança**: eventos `agent.changes`, `agent.action`, `app.recipe` (com agente de origem e destino) e
  `settings.language`; alertas `agent.start_failed` e `agent.incompatible`; bloqueio da abertura quando a chave de IA
  é detectada como incompatível (FR-014, FR-016, FR-024).

A entrega é em fases independentes (ver "Fases de entrega"): a fundação e o idioma não dependem dos agentes; o OpenCode é
o MVP; o OpenHands só entra depois de passar por um portão de validação técnica.

## Technical Context

**Language/Version**: Go 1.26 (backend, binário estático único); TypeScript 5 (frontend); shell Bash (entrypoints das
imagens dos ambientes).

**Primary Dependencies**: as já existentes (`gorilla/websocket`, `modernc.org/sqlite`, `gopkg.in/yaml.v3`, Lit e
`@material/web`). **Nenhuma dependência nova no plano de controle.** Nas imagens dos ambientes: o binário do OpenCode e,
no OpenHands, o runtime Python do projeto (versões fixas, ver [research.md](research.md), R4 e R5).

**Storage**: SQLite (WAL) em `/data/craftero.db`; migração `0014_agents_preview.sql` (coluna `preview_port` em
`recipe_versions` e ajuste do comando e da porta da Receita padrão). O idioma fica no JSON `general` de `org_settings` (sem
migração). O estado de cada agente fica em pastas próprias do `/home/craftero` persistente de cada app (FR-010, FR-015).

**Testing**: `go test` (unidade: registro de agentes, geradores de configuração, política de aprovação, rotas do proxy;
contrato do proxy com `httptest`), testes de integração em `tests/integration` (abrir, salvar, conflito, prévia,
idempotência do início do app, troca de agente, atividade), Playwright + axe-core para a barra e a página de prévia
(WCAG AA), testes do frontend (`web/tests`) para o i18n em `en-US` e a Receita, e o teste de memória existente.

**Target Platform**: Linux (amd64 e arm64), contêineres Docker, atrás do túnel ou proxy reverso só com tráfego web TCP.

**Project Type**: web-service (backend Go + SPA embutida) com imagens de ambiente à parte em `workspace-image/`.

**Performance Goals**: ambiente com o agente novo pronto em até 60 s (SC-005); "Ver o app" abre a prévia em até 10 s com
o app rodando (SC-009); troca de idioma e de agente aplicadas em até 1 min (SC-002, SC-010).

**Constraints**: plano de controle abaixo de 512 MB e sem processo residente novo (FR-018); nenhum segredo em variável de
ambiente, tela, log, erro ou auditoria (FR-006, FR-024, FR-026); texto da interface só por i18n (FR-017); o agente nunca
recebe o socket do Docker nem acesso ao plano de controle (FR-009); interface do agente em tema escuro e sob o caminho
`/w/{slug}/` (portão G1).

**Scale/Scope**: porte da v1 (200 usuários, 500 apps, 20 ambientes ligados). Cerca de 2 telas novas (página de prévia,
seção de idioma em Configurações), mudanças em 3 (Receitas, moldura do editor, Apps em lote) e 1 catálogo de textos novo
(`en-US.json`, cerca de 800 chaves).

**Validações pendentes** (sem acesso à internet nesta elaboração; todos os fatos sobre OpenCode e OpenHands vêm de
conhecimento prévio e precisam ser confirmados nas versões escolhidas; ver [research.md](research.md), G1 a G5 e V1 a V6):

- **G1 (portão, bloqueante)**: cada interface de conversa precisa funcionar sob o prefixo `/w/{slug}/` do proxy.
- **G2 (portão do OpenHands)**: executar comandos no próprio contêiner, sem o Docker do host, com memória aceitável.
- **G3**: o app Streamlit da Receita padrão funciona sob a prévia isolada por `sandbox`.
- **G4**: interface em `en-US` e `pt-BR` ou fallback; **G5**: OpenCode e OpenHands aceitam Azure OpenAI e Foundry.

## Constitution Check

*GATE: avaliado antes da Fase 0 e reavaliado após a Fase 1.*

| Princípio | Verificação | Resultado |
|---|---|---|
| I. Leveza | Nenhum processo residente novo no plano de controle: salvar, prévia e auditoria usam `exec` sob demanda, e a prontidão e a prévia são rotas do proxy existente. O custo recai nos ambientes (desligados por padrão e por TTL). Imagens separadas por agente evitam inchar as demais. O OpenHands tem memória maior por ambiente, medida no portão G2 antes de liberar. O catálogo `en-US` soma cerca de 40 KB ao frontend | Passa, com medição obrigatória (SC-006, G2) |
| II. Simplicidade para não técnicos | Interface de conversa no lugar da IDE; botões simples na barra; avisos em linguagem simples; escolha de agente e idioma só do admin; textos por i18n. **Mas**: "Material Design em tema escuro e WCAG AA" não pode ser garantido na interface de terceiros dos agentes | Passa: emenda E1 aplicada (constituição v1.2.0) |
| III. Provisionamento nativo e idempotente | Imagem escolhida pelo agente (não por script por Receita); iniciar o app é idempotente (sonda a porta antes); comando e porta vêm da Receita, não do código | Passa |
| IV. Desacoplamento por contrato | O ambiente continua substituível só pela Receita; o registro de agentes e o contrato de execução tornam o agente uma entrada de tabela; apps publicados não são afetados | Passa |
| V. Segurança e governança | Chave de IA em arquivo `0600` montado só para leitura, nunca em variável de ambiente; AGENTS.md somente leitura e reaplicado; auditoria de arquivos e comandos sem segredos; prévia atrás de sessão, área e bloqueio de edição; isolamento por `sandbox` contra o app usar a sessão do Craftero; política de aprovação da Receita traduzida e, na dúvida, bloqueada. O texto da conversa não é auditado | Passa, com o risco R-SEC tratado em [research.md](research.md), R7 e G3 |
| VI. Trabalho nunca se perde | Estado de cada agente persistido no `/home/craftero` do app; trocar de agente não apaga o estado do anterior; conflito no envio nunca sobrescreve sem confirmação | Passa |
| VII. Self-hosted e multi-tenant | Imagens publicadas pelo Craftero e substituíveis; idioma é configuração da organização; nenhum serviço hospedado pelo fornecedor (**verificar no G1 que a interface do OpenCode não busca recursos externos**) | Passa, com verificação |
| Restrições técnicas ("Idioma padrão pt-BR") | O idioma passa a ser configurável, com `pt-BR` como padrão | Passa: emenda E2 aplicada (v1.2.0) |

### Emendas à constituição (aplicadas em 2026-10-09)

As emendas abaixo foram aplicadas em `.specify/memory/constitution.md` (versão 1.1.0 → 1.2.0, mudança MINOR por orientação
ampliada). O texto final da E1 troca "buscar a melhor aderência possível" por registrar cada lacuna como exceção documentada,
para ficar verificável. A versão 1.2.1 (PATCH, mesmo dia) acrescentou que o texto da interface própria dos agentes sem tradução
no idioma do sistema segue o idioma do produto e entra no mesmo registro de exceções.

- **E1 (Princípio II)**: acrescentar: "Exceção: interfaces de terceiros embutidas no ambiente (editor e agentes de código)
  MUST ser exibidas em tema escuro e ter cada lacuna de acessibilidade que o Craftero não puder
  corrigir registrada como exceção documentada (agente, versão e lacuna), revista a cada atualização; o texto da interface
  própria sem tradução no idioma do sistema segue o idioma do produto e entra no mesmo registro. Os
  elementos controlados pelo Craftero continuam sujeitos integralmente à regra." (decisão do FR-027.)
- **E2 (Restrições técnicas)**: trocar "Idioma padrão pt-BR" por "Idioma padrão pt-BR; o admin pode escolher outro entre os
  idiomas entregues (pt-BR e en-US na spec 003)."

### Reavaliação após a Fase 1 (desenho concluído)

O desenho não acrescentou violações novas. Os itens que mudam de estado:

| Princípio | Situação após o desenho |
|---|---|
| I. Leveza | Confirmado: salvar, prévia, prontidão e auditoria usam o proxy e o `exec` existentes, sem processo residente. A auditoria roda ao salvar e ao fechar a última janela, não em laço |
| II. Simplicidade | As emendas E1 e E2 continuam necessárias; a barra do Craftero e a `PreviewPage` cumprem Material Design em tema escuro e WCAG AA integralmente |
| IV. Desacoplamento | O registro de agentes (`contracts/agent-registry.md`) e o contrato de execução estável (`contracts/workspace-runtime.md`) tornam a troca de agente uma configuração da Receita |
| V. Segurança | O risco de a prévia agir como a pessoa fica mitigado por `sandbox` e por `GET` sem efeito colateral, mas **depende de G3**; a chave de IA continua legível pelo próprio agente (mesmo nível do Zoo Code), documentado em R6 |
| VII. Self-hosted | Depende de G1: se a interface do OpenCode carregar recursos do fornecedor, o agente não passa |

### Riscos principais

1. **G1 (caminho `/w/{slug}/`)** é o maior risco técnico: interfaces de conversa costumam usar caminhos absolutos (`/assets`, `/api`),
   que colidiriam com as rotas do Craftero. Sem solução pequena e estável, o agente é adiado e a spec é reaberta para decidir
   um endereço próprio por ambiente.
2. **G3 (prévia isolada)**: o `sandbox` quebra apps que dependem de cookies, `localStorage` ou verificação de origem; o Streamlit
   padrão precisa de validação.
3. **OpenHands (G2)**: peso e modelo de execução próprios; pode não caber no limite por ambiente nem rodar sem o Docker do host.
4. **Fatos não verificados**: nenhuma informação sobre o OpenCode ou o OpenHands foi confirmada na internet nesta elaboração.
5. **Tema escuro**: a constituição o exige das interfaces de terceiros; se uma versão de agente não o permitir, o agente não é liberado
   (`research.md` R6).

## Project Structure

### Documentation (this feature)

```text
specs/003-openhands-opencode-support/
├── plan.md              # Este arquivo
├── research.md          # Fase 0: decisões, alternativas e portões de validação
├── data-model.md        # Fase 1: entidades, colunas, eventos de auditoria
├── quickstart.md        # Fase 1: roteiros de validação ponta a ponta
├── contracts/
│   ├── agent-registry.md      # Registro de agentes e geradores de configuração
│   ├── workspace-runtime.md   # Emenda ao contrato de execução do ambiente (spec 001)
│   └── api.md                 # Rotas novas e alteradas (API e proxy)
├── checklists/requirements.md
└── tasks.md             # Fase 2 (/speckit-tasks; não criado aqui)
```

### Source Code (repository root)

```text
internal/
├── recipes/
│   ├── agents.go            # NOVO: registro de agentes (kind, imagem, sonda, chaves aceitas, geradores)
│   ├── editor.go            # ParseEditorConfig passa a validar pelo registro
│   └── repo.go              # Version ganha PreviewPort
├── workspaces/
│   ├── service.go           # start(): imagem por agente, locale do idioma, arquivos por agente; Open: campos novos
│   ├── agentcfg.go          # NOVO: gera opencode.json / openhands.toml e traduz a política de aprovação
│   ├── agentsmd.go          # NOVO: AGENTS.md da Receita + apêndice da plataforma (idioma, prévia, publicação)
│   ├── actions.go           # NOVO: Changes, Save (commit/pull/push), Preview (iniciar e sondar), via exec
│   ├── compat.go            # NOVO: compatibilidade chave de IA x agente (FR-005, FR-016)
│   ├── mounts.go            # PrepareMounts: arquivos de IA por agente
│   └── zoo_settings.go      # language deixa de ser fixo
├── runtime/docker/          # sem mudança de porta; Exec detached para o app da prévia
├── proxy/proxy.go           # rotas _ready e preview/, atividade da prévia, cabeçalhos de isolamento
├── api/
│   ├── workspace_handlers.go    # my/apps/{id}/changes, save, preview, publication
│   ├── recipes_handlers.go      # agente novo, previewPort
│   ├── apps_handlers.go         # verificação prévia de troca de Receita (avisos de chave)
│   └── connections_handlers.go  # settings: language
├── apps/recipe_update.go    # auditoria com agente de origem e destino
├── settings/settings.go     # Language
├── config/config.go         # imagens por agente (derivadas da padrão, substituíveis)
├── aikeys/aikeys.go         # Kind(baseURL): openai, azure ou foundry (compatibilidade, R12)
├── i18n/                    # catálogos embutidos pt-BR e en-US para textos gerados no servidor (R11)
├── audit/ alerts/           # novas ações e tipos
└── db/migrations/0014_agents_preview.sql
workspace-image/
├── Dockerfile               # IDE (inalterado em conteúdo)
├── Dockerfile.opencode      # NOVO
├── Dockerfile.openhands     # NOVO (após o portão G2)
├── lib/common.sh            # NOVO: preparo comum (repositório, chave SSH, dependências Python)
├── entrypoint.sh            # IDE; passa a usar lib/common.sh
├── entrypoint-opencode.sh   # NOVO
└── entrypoint-openhands.sh  # NOVO
web/src/
├── pages/EditorFramePage.ts # barra com ações para agentes de conversa; sonda `_ready`; idioma do iframe
├── pages/PreviewPage.ts     # NOVO: inicia o app e leva à prévia
├── pages/RecipesPage.ts     # lista de agentes com descrição, previewPort
├── pages/SettingsPage.ts    # seção de idioma
├── components/full-page.ts  # pageHeader aceita ações
├── i18n/en-US.json          # NOVO
└── api/types.ts
.github/workflows/workspace-image.yml   # matriz de imagens (IDE, OpenCode, OpenHands)
tests/{integration,e2e,contract}/       # novos testes (ver Testing)
```

**Structure Decision**: o mesmo binário e o mesmo repositório da spec 001: o backend Go com a SPA embutida, mais três
imagens de ambiente em `workspace-image/`. Nenhum serviço novo. As ações de salvar e de prévia ficam em
`internal/workspaces` (que já fala com o contêiner), e a moldura do editor continua sendo a única página do ambiente.

## Fases de entrega

Cada fase é entregável e testável sozinha; a ordem reduz o risco (os portões G1 a G3 antes de investir nas imagens).

**Mapa para as fases de `tasks.md`**: Fase 0 = Fase 1 de tarefas (portões); Fase 1 daqui = Fase 2 de tarefas (Fundação), mais a
US5 (idioma) que é uma fase à parte nas tarefas; Fases 2 e 3 daqui = US1 (com a prévia como terceiro corte); Fase 4 = US2;
Fase 5 = US3; a governança e a auditoria completa (US4) fecham a entrega.

| Fase | Conteúdo | Histórias | Portão de saída |
|---|---|---|---|
| 0. Validação técnica | Spikes G1 (prefixo `/w/`), G3 (Streamlit sob `sandbox`), G4, G5; medir memória do OpenCode | todas | Decisão por agente: segue, adia ou reabre a spec |
| 1. Fundação | Registro de agentes; contrato de execução; `_ready`; imagem por agente; `lib/common.sh`; `internal/i18n` do servidor; auditoria `app.recipe` com agentes | 3, 4 | Agentes atuais passam nos testes existentes sem mudança de comportamento (FR-003) |
| 1b. Idioma do sistema | `settings.Language`, `Me.language`, `en-US.json`, locale nos ambientes (independente dos agentes) | 5 | SC-010 |
| 2. OpenCode (MVP) | Imagem, configuração da chave e da política, AGENTS.md com apêndice, barra, salvar, conflito, status da publicação, compatibilidade | 1, 4 | SC-001, SC-003, SC-005 |
| 3. Prévia | `POST preview`, rota `preview/`, `PreviewPage`, isolamento, atividade, Receita padrão com comando e porta | 1 | SC-009, teste de isolamento |
| 4. OpenHands | Imagem, execução local, política de aprovação, auditoria parcial | 2 | G2 (memória e execução sem Docker do host), SC-004 |
| 5. Troca e lote | Verificação prévia de chave na troca de Receita, aplicação em lote, alertas | 3 | SC-002 |

## Complexity Tracking

> Preenchido porque há decisões que acrescentam superfície ou risco e precisam de justificativa.

| Item | Por que é necessário | Alternativa mais simples rejeitada porque |
|---|---|---|
| Três imagens de ambiente em vez de uma | FR-012: um agente não pode aumentar o tamanho nem o tempo de início dos ambientes dos outros; o OpenHands traz um runtime Python e uma interface web pesados | Uma imagem única com todos os agentes engordaria todos os ambientes e acoplaria as atualizações |
| `lib/common.sh` e refatoração do `entrypoint.sh` atual | Evita copiar cerca de 100 linhas de preparo (repositório, chave, dependências) em três entrypoints | Duplicar o preparo em cada entrypoint divergiria com o tempo |
| Rota `preview/` no proxy com `Content-Security-Policy: sandbox` | O app gerado pela IA roda no mesmo endereço do Craftero (decisão do spec); o `sandbox` sem `allow-same-origin` impede que ele use a sessão e a API do Craftero | Servir sem isolamento permitiria código gerado agir como a pessoa; um domínio separado foi descartado na clarificação |
| AGENTS.md com apêndice da plataforma | Faz a IA seguir o idioma do sistema e conhecer a prévia, o salvamento e o arquivo de erro da publicação sem alterar a Receita | Editar o texto de cada Receita seria uma duplicação por Receita (Princípio III) |
| Coluna `preview_port` e uso do `start_command` já existente | A Receita precisa dizer como iniciar o app e em que porta ele responde (FR-023) | Descobrir a porta automaticamente é frágil e dificulta a sonda idempotente |
