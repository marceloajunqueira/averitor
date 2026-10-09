---

description: "Lista de tarefas do Craftero: Novos agentes de código (OpenCode e OpenHands) nas Receitas"
---

# Tasks: Novos agentes de código (OpenCode e OpenHands) nas Receitas

**Input**: documentos de design em `/specs/003-openhands-opencode-support/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição (Fluxo de Desenvolvimento e Qualidade) exige testes para o que muda de
comportamento (integração para etapas, medição de memória, acessibilidade), e o plano lista as propriedades de segurança da
prévia e do salvamento como testes obrigatórios. Por isso este arquivo inclui só esses testes, marcados como "Test". Demais
testes de unidade são opcionais.

**Organization**: tarefas agrupadas por user story, na **ordem de prioridade** da spec: US1 (P1, MVP); US2, US3 e US5 (P2); US4
(P3). Numeração das histórias: US1 OpenCode; US2 OpenHands; US3 Troca de agente; US4 Governança; US5 Idioma do sistema.

**Aviso**: o ambiente em que este arquivo foi escrito **não tem Go instalado** e não há acesso à internet. Os fatos sobre
OpenCode e OpenHands estão marcados "a validar" em `research.md`; os portões da Fase 1 os confirmam antes das tarefas que dependem
deles. Toda tarefa de código termina com `go build ./...`, `go vet ./...` e os testes da área, na implementação.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US5 conforme spec.md
- Caminhos exatos nas descrições; restrições do data-model.md citadas literalmente

## Path Conventions

Aplicação web em um único repositório (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `workspace-image/`, `tests/`.

---

## Phase 1: Setup e portões (Gates)

**Purpose**: decisões e validações técnicas que bloqueiam o restante

**⚠️ CRITICAL**: T002 e T004 bloqueiam as tarefas de código do OpenCode; T005 bloqueia só a US2; registrar cada resultado em
uma seção "Resultados dos portões" no fim de `specs/003-openhands-opencode-support/research.md`

- [X] T001 Gate: emendas E1 (Princípio II) e E2 (Restrições técnicas) de `specs/003-openhands-opencode-support/plan.md` aplicadas em `.specify/memory/constitution.md` em 2026-10-09, versão 1.1.0 → 1.2.0, com o Sync Impact Report atualizado (feito por `/speckit-constitution`)
- [X] T002 Gate G1 (OpenCode) (resultado em `research.md`: passa com a reescrita e o script do proxy; testado no Chromium e, em Go, com o binário real; a imagem Docker em si não foi construída aqui): em um servidor de teste, subir o OpenCode (versão candidata, modo web em `0.0.0.0:13337`) atrás do proxy `/w/{slug}/` e confirmar que ativos, chamadas de API e WebSockets funcionam sob o prefixo e que nenhuma requisição vai a um serviço externo do fornecedor (aba Rede); registrar a versão fixada e a decisão (segue, adia ou reabre a spec)
- [X] T003 Gate G3 (resultado em `research.md`: passa com o script de compatibilidade da prévia; os flags do Streamlit não mudam): abrir o app Streamlit da Receita padrão servido com `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads` (sem `allow-same-origin`), `Origin: null` reescrito para o `Host` público e `Access-Control-Allow-Origin: *`; confirmar componentes e WebSocket; registrar os ajustes que o comando de início da Receita padrão precisa (por exemplo, desligar a verificação de CORS e de XSRF do Streamlit) ou, se inviável, reabrir a pergunta de isolamento da spec
- [X] T004 Gate V1, V2, G4 e G5 (OpenCode) (resultado em `research.md`; chave Azure/Foundry não aceita por decisão, só `openai`): confirmar na documentação da versão fixada o caminho de saúde, `OPENCODE_CONFIG`, `{file:...}` em `apiKey`, o bloco `permission` (padrões de `bash`), o plugin de ferramenta (para `agent-actions.jsonl`), o **tema escuro** (sem ele, o agente não é liberado, FR-027), a **ordem de precedência entre o arquivo montado e a configuração do projeto** (se um `opencode.json` gravável na pasta do app pode sobrepor a política; ver `research.md` R6), o idioma da interface (`pt-BR` e `en-US`) e o suporte a chave Azure OpenAI e Foundry; registrar o resultado em `research.md`
- [ ] T005 Gate G2, V3 e G1 (OpenHands) (**adiado**, ver `research.md`: OpenHands 1.x não usa `openhands.toml`, a interface web só vem na imagem Docker e o gerador de T058 precisa ser redesenhado; T054 a T060 ficam bloqueados): rodar o OpenHands (versão candidata) no modo de execução local dentro do contêiner, sem o socket do Docker e com a chave em arquivo; medir a memória (`docker stats`), conferir a interface sob `/w/{slug}/`, o modo de confirmação, a precedência da configuração do projeto, o tema escuro (sem ele, o agente não é liberado, FR-027), o formato dos eventos persistidos e o idioma; registrar a decisão (a fase da US2 só segue se passar)
- [ ] T006 Gate V4 e V5: com a imagem de teste, confirmar que (a) um processo iniciado por `exec` destacado como `craftero` sobrevive ao fim do `exec` e é alcançável pela rede do app, e (b) `git fetch`, `git push` em avanço rápido e `git diff --name-status origin/main` funcionam com a chave de implantação e a identidade do `workspace-image/git-identity-wrapper.sh` contra um Gitea de teste; registrar em `research.md`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: base compartilhada que DEVE existir antes de qualquer user story

**⚠️ CRITICAL**: nenhuma user story começa antes desta fase terminar; ao fim dela os agentes atuais continuam idênticos (FR-003)

- [X] T007 Criar a migração `internal/db/migrations/0014_agents_preview.sql` conforme `data-model.md`: `ALTER TABLE recipe_versions ADD COLUMN preview_port INTEGER NOT NULL DEFAULT 0`; `UPDATE recipe_versions` definindo `start_command` com o comando do Streamlit (com `{{preview.port}}`; os ajustes de T003 — CORS/XSRF — entram nesta migração, ainda não lançada, e em `internal/recipes/default/recipe.go`) e `preview_port = 8501` **somente** nas versões das Receitas chamadas `Padrão` (`internal/recipes/default.Name`) que ainda têm `start_command = ''`; não alterar `agents_md` nem `editor_config`
- [X] T008 [P] Criar o registro de agentes em `internal/recipes/agents.go` (`AgentSpec` com `ID`, `Kind` (`ide` ou `chat`), `ImageSuffix`, `ReadyPath`, `KeyKinds` (`openai`, `azure`, `foundry`), `MinContext`, `DescriptionKey`, `ActionAudit` (`full` ou `files`) e `Released`; os `Render` ficam em `internal/workspaces`, indexados pelo ID do agente, para evitar ciclo de importação) com os quatro agentes iniciais de `contracts/agent-registry.md` e as constantes `AgentOpenCode = "opencode"` e `AgentOpenHands = "openhands"`; com testes em `internal/recipes/agents_test.go`
- [X] T009 Atualizar `internal/recipes/editor.go`: `ParseEditorConfig` valida o `agent` pelo registro de T008 (valor desconhecido continua `ErrInvalid` com "agente de código"); `zoo` só vale com `zoo-code`; o agente padrão continua `zoo-code`; ajustar `internal/recipes/editor_test.go` sem mudar os casos de `zoo-code` e `github-copilot`
- [X] T010 [P] Estender `internal/recipes/repo.go`: `Version` e `VersionSpec` ganham `PreviewPort int` (coluna `preview_port INTEGER NOT NULL DEFAULT 0`), lido e gravado em `AddVersion`/`GetVersion`; `ImageOr(def string)` mantém a assinatura (o parâmetro é a imagem padrão do agente) e `Version.ImageFor(base, imageFor)` (em `agents.go`) calcula essa imagem; devolve a imagem da versão se houver, senão `agentDefault` (a imagem padrão do agente, calculada pelo chamador; `research.md` R3), com testes em `internal/recipes/repo_test.go`
- [X] T011 Estender `internal/recipes/service.go` com as regras de `data-model.md`: `start_command` com "até 1024 caracteres, sem quebra de linha", aceitando os marcadores `{{preview.port}}` e `{{preview.basePath}}` (qualquer outro `{{...}}` → `ErrInvalid`); `preview_port` igual a "`0` ou entre 1024 e 65535, diferente de 13337" e "obrigatória quando `start_command` não é vazio"; testes em `internal/recipes/service_test.go`
- [X] T012 [P] Atualizar `internal/api/recipes_handlers.go`: DTOs de versão com `previewPort` (entrada e saída) e mensagens de erro de validação de T011; teste em `internal/api/router_test.go` ou arquivo de teste de Receitas existente
- [X] T013 [P] Estender `internal/config/config.go` com `WorkspaceImageOpenCode` e `WorkspaceImageOpenHands` (`CRAFTERO_WORKSPACE_IMAGE_OPENCODE` e `CRAFTERO_WORKSPACE_IMAGE_OPENHANDS`) e a função `AgentImage(base, suffix string)`, que deriva o nome inserindo o sufixo antes da etiqueta (`ghcr.io/dono/craftero-workspace:latest` → `ghcr.io/dono/craftero-workspace-opencode:latest`); a variável explícita vence a derivação; testes em `internal/config/config_test.go`
- [X] T014 Ligar a imagem por agente (depende de T008, T010 e T013): trocar as chamadas `ver.ImageOr(s.DefaultImage)` por `ver.ImageOr(config.AgentImage(<base ou variável do agente>, spec.ImageSuffix))` com o `spec` do agente da versão, em `internal/workspaces/service.go` (`start`) e `internal/apps/service.go` (`Create`), passando as imagens por agente desde `cmd/craftero/main.go`; garantir que a imagem auxiliar (`HelperImage`) continua a padrão
- [X] T015 Adicionar ao proxy a rota `GET /w/{slug}/_ready` em `internal/proxy/proxy.go`: mesmas checagens de sessão, área e bloqueio do editor; sonda `GET http://{Addr(app.ID)}{readyPath}` do agente (campo novo no `Proxy` que devolve o agente do app) e responde `200 {"ready":true}` ou `503 {"ready":false}`; não conta como atividade; testes em `tests/integration/proxy_ready_test.go` (o pacote `proxy` não tem testes próprios) cobrindo `zoo-code` (`/healthz`), sessão ausente, fora da área e bloqueio de outra pessoa
- [X] T016 Estender `internal/workspaces/service.go` (`OpenResult`) e `web/src/api/types.ts` com `agent`, `ui` (`ide` ou `chat`) e `preview` (booleano: `start_command` e `preview_port` definidos na Receita); preencher em `Open` (mesmo arquivo de T014: não paralelizar)
- [X] T017 Trocar a sonda de prontidão de `${base}healthz` por `${base}_ready` em `web/src/pages/EditorFramePage.ts` (mesmos `READY_POLL_MS` e `READY_TIMEOUT_MS`); atualizar `web/tests` e `tests/e2e/open_workspace.spec.ts` se citarem `healthz`
- [X] T018 [P] Criar `workspace-image/lib/common.sh` extraindo, sem mudar o comportamento, o preparo do `workspace-image/entrypoint.sh` que não depende do agente (diretórios, chave SSH, `git init/fetch/checkout`, exclusão do `AGENTS.md`, identidade, instalação do `requirements.txt` em segundo plano com `~/.craftero/deps.status`); `entrypoint.sh` passa a carregar o `common.sh`; validar com `bash -n` nos dois arquivos
- [X] T019 [P] Atualizar `.github/workflows/workspace-image.yml` para uma matriz de imagens (`include` com `image` e `dockerfile`, cache por imagem), hoje só com `craftero-workspace`; a entrada do OpenCode é acrescentada em T035 e a do OpenHands em T059
- [X] T020 [P] Registrar em `internal/audit/audit.go` (ou no arquivo de constantes de ações) e `internal/alerts/alerts.go` as ações e tipos novos de `data-model.md`: `settings.language`, `workspace.save`, `agent.changes`, `agent.action`, `workspace.preview` e os alertas (`messageKey` `alert.agent_incompatible` e `alert.agent_start_failed`, como o `alert.publication_failed` existente), mantendo a máscara de detalhes sensíveis existente
- [X] T021 [P] Implementar `internal/i18n` (hoje vazio) para textos gerados no servidor (`research.md` R11): catálogos embutidos `pt-BR` e `en-US` (`embed`) e `T(lang, key string, params map[string]string) string`, com queda para `pt-BR` quando a chave falta; chaves iniciais: mensagem de commit ("Alterações feitas no Craftero"), apêndice do AGENTS.md (T038); testes em `internal/i18n/i18n_test.go` (ambos os catálogos têm as mesmas chaves)
- [X] T022 [P] Criar `aikeys.Kind(baseURL string) string` em `internal/aikeys/aikeys.go`, no molde de `IsAzure`: `foundry` para o sufixo `.services.ai.azure.com`, `azure` para `.openai.azure.com` e `.cognitiveservices.azure.com`, `openai` nos demais; testes em `internal/aikeys/aikeys_test.go`
- [X] T023 [P] Test: regressão dos agentes atuais em `tests/integration/agents_regression_test.go`: com a migração `0014` aplicada, Receitas com `zoo-code` e `github-copilot` abrem como antes (imagem, `CRAFTERO_AGENT`, arquivos montados, `_ready` em `/healthz`) e Receitas personalizadas mantêm `start_command` e `preview_port` inalterados

**Checkpoint**: registro, migração, imagem por agente e prontidão prontos; os agentes atuais passam em `go test ./...`

---

## Phase 3: User Story 1 - Admin escolhe OpenCode como agente da Receita (Priority: P1) 🎯 MVP

**Goal**: apps de uma Receita com OpenCode abrem só com a interface de conversa, ligada à chave de IA do app, com resumo das
alterações, botão "Salvar no repositório", andamento da publicação e "Ver o app" em janela nova.

**Independent Test**: roteiros 2, 3 e 4 de `quickstart.md`. Criar a Receita com `opencode`, criar o app, abrir como membro da
área, pedir uma alteração, ver o resumo, salvar, acompanhar a publicação e abrir a prévia.

**Depende de**: T001 a T004 e T006 (portões) e da Fase 2.

### Tests for User Story 1 ⚠️

> Escrever primeiro; devem falhar antes da implementação

- [X] T024 [P] [US1] Test: contrato do gerador do OpenCode em `internal/workspaces/agentcfg_test.go`: `safe` e `full` geram `opencode.json` com `autoupdate=false`, `share=disabled`, tema escuro (obrigatório, FR-027), provedor e modelo da chave; a lista `deny` nunca vira permissão; o segredo só aparece em `ai-key` com modo `0600` (nunca em `opencode.json`, variável de ambiente ou log); o mesmo `RenderInput` gera os mesmos bytes
- [X] T025 [P] [US1] Test: `internal/workspaces/agentsmd_test.go`: o AGENTS.md montado traz o texto da Receita e o apêndice da plataforma **no fim**, **em `pt-BR` e em `en-US`** conforme o idioma recebido (instrução de responder no idioma do sistema, prévia, salvamento e os caminhos `~/.craftero/last-save.txt` e `~/.craftero/last-publication-error.txt`, com a instrução de consultá-los a cada mensagem da pessoa), e continua montado somente leitura
- [X] T026 [P] [US1] Test: `internal/workspaces/compat_test.go`: chave ausente, tipo (`aikeys.Kind`) não aceito pelo agente (`KeyKinds`) e `ContextWindow` abaixo de `MinContext` devolvem o motivo (`key_missing`, `key_unsupported`, `context_small`); `zoo-code` e `github-copilot` seguem como hoje
- [X] T027 [P] [US1] Test (feito em `tests/integration/workspace_actions_test.go`, com git e processos reais locais; o harness do `wsEnv` vive em `integration`): contrato de `GET .../changes`, `POST .../save` (`pushed`, `nothing`, `conflict` quando `origin/main` avançou, sem mesclagem automática e com o trabalho preservado no commit local, e `unreachable`), `POST/GET .../preview` e `GET .../publication` em `tests/contract/workspace_actions_test.go` (repositório e runtime de teste), conforme `contracts/api.md`
- [X] T028 [P] [US1] Test (feito em `tests/integration/proxy_preview_test.go`): contrato da rota `preview/` em `internal/proxy/preview_test.go`: cabeçalhos `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads` (sem `allow-same-origin`), `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy: same-origin`, `Access-Control-Allow-Origin: *`; cookie de sessão removido; `Origin: null` reescrito para o `Host`; negado sem sessão, fora da área ou sem o bloqueio; conta como atividade
- [ ] T029 [P] [US1] Test (parcial: `tests/integration/chat_agent_open_test.go` cobre imagem, arquivos, `agent.incompatible`, alertas e `workspace.in_use`; faltam, com Docker e a imagem, o `_ready` em 60 s e a persistência depois do TTL): integração em `tests/integration/chat_agent_open_test.go`: abrir ambiente `opencode` (imagem e runtime de teste), `_ready` fica `200` **em até 60 s** (SC-005), bloqueio `agent.incompatible` com alerta quando falta a chave, falha ao iniciar gera o alerta `agent.start_failed`, o estado do agente (conversa e configuração) persiste depois de desligar por TTL e reabrir (FR-010), segundo usuário recebe `workspace.in_use`
- [ ] T030 [P] [US1] Test (escrito, não executado: exige `CRAFTERO_TEST_DOCKER=1` e `CRAFTERO_TEST_OPENCODE_IMAGE`): isolamento do OpenCode em `tests/integration/opencode_isolation_test.go`: da imagem `-opencode` em execução, o agente não vê `/var/run/docker.sock`, não alcança `http://{craftero}:8080` nem a rede de outro app (FR-009, SC-004)
- [X] T031 [P] [US1] Test: variáveis do ambiente em `tests/integration/workspace_env_secrets_test.go` (o `workspace_env_test.go` já existe e é o harness): o `Env` do contêiner e os arquivos montados não contêm variáveis nem segredos da publicação (`internal/appenv`) e os valores definidos pela pessoa não aparecem na auditoria nem nos logs (FR-026)
- [X] T032 [P] [US1] Test (roda com o binário real do OpenCode via `OPENCODE_BIN`; sem ele é pulado; a mitigação de R6 é `OPENCODE_CONFIG_CONTENT`): política não ampliável em `tests/integration/agent_policy_test.go`: um arquivo de configuração do agente gravado na pasta do app (por exemplo, `opencode.json` liberando todos os comandos) não muda a política efetiva da Receita (FR-021); se T004 mostrar que o projeto sobrepõe o arquivo montado, o teste valida a mitigação de `research.md` R6
- [X] T033 [P] [US1] Test (a prévia abre com `Origin: null` e o cookie de sessão **é enviado** pelo navegador, por ser do mesmo site; por isso a API recusa `Origin: null` nas rotas autenticadas, em `internal/api/crossorigin.go`): isolamento da prévia em `tests/e2e/preview_isolation.spec.ts` (Playwright): dentro da janela `/w/{slug}/preview/`, `fetch('/api/v1/me', {credentials:'include'})` falha, o armazenamento da SPA não é lido e um `POST` à API não leva o cookie de sessão (FR-022)
- [X] T034 [P] [US1] Test (feito em `tests/integration/workspace_actions_test.go`): idempotência e tempo da prévia em `tests/integration/preview_idempotent_test.go`: com a porta já aberta (pela IA ou por um clique anterior) `Preview` não inicia segunda instância e devolve `running` **em até 10 s** (SC-009); com a porta fechada inicia uma vez e devolve `starting`; sem `start_command` devolve `unconfigured`

### Implementation for User Story 1 — imagem e ambiente

- [X] T035 [US1] (imagem ainda não construída: sem Docker aqui) Criar `workspace-image/Dockerfile.opencode`: base `debian:bookworm-slim` como a imagem atual, mesmo usuário `craftero` (uid/gid 1000), `git`, `openssh-client`, `python3` e `pip` como hoje, o binário do OpenCode na versão fixada em T002 (`ARG OPENCODE_VERSION`), **sem code-server**, `LABEL craftero.image="1"`, `EXPOSE 13337` e `ENTRYPOINT` do script de T036; reutilizar `git-identity-wrapper.sh`; acrescentar a entrada `{image: craftero-workspace-opencode, dockerfile: Dockerfile.opencode}` à matriz de `.github/workflows/workspace-image.yml` (T019)
- [X] T036 [US1] (testado no host com o binário real e um repositório local; a política vai por `OPENCODE_CONFIG_CONTENT`, que vence o `opencode.json` do projeto) Criar `workspace-image/entrypoint-opencode.sh`: carrega `lib/common.sh`, define `OPENCODE_CONFIG=/run/craftero/opencode.json`, converte `CRAFTERO_LOCALE` no idioma do agente, copia o plugin de auditoria de comandos para a pasta de configuração do agente (escreve linhas em `~/.craftero/agent-actions.jsonl`), desliga telemetria, atualização automática e compartilhamento e inicia o OpenCode em `0.0.0.0:13337` com a pasta de trabalho `/home/craftero/{app}`; estado em `~/.local/share/opencode` e `~/.config/opencode`; se uma nova versão não conseguir ler o estado gravado, **não apaga nada**: move para `*.bak`, inicia limpo e grava o código `state_reset` em `~/.craftero/agent-notice.txt`; encerra o agente e o app da prévia no `SIGTERM`; validar com `bash -n`

### Implementation for User Story 1 — backend

- [X] T037 [US1] Criar `internal/workspaces/agentcfg.go` com o gerador do OpenCode: `opencode.json` (provedor compatível com a OpenAI com `baseURL` e `model` da chave, `apiKey` por `{file:/run/craftero/ai-key}`, `autoupdate=false`, `share=disabled`, tema escuro (obrigatório, FR-027)) e o bloco `permission` traduzido da política de aprovação (`safe`: editar livre e comandos com confirmação exceto os de `allow`, `deny` bloqueia e nega a leitura de `/run/craftero/*`; `full`: comandos liberados, mantendo `deny`); regra sem equivalente fica no lado mais restritivo (FR-021); `ai-key` com modo `0600`; aplicar a mitigação de precedência de `research.md` R6 se T004 a exigir; registrar como `Render` do agente `opencode` em `internal/recipes/agents.go`; definir `ActionAudit` como `full` só se T004 confirmar a captura confiável de comandos (senão `files`)
- [X] T038 [P] [US1] Criar `internal/workspaces/agentsmd.go`: monta o AGENTS.md da Receita + o apêndice da plataforma no fim, com os textos vindos de `internal/i18n` (T021) em `pt-BR` e `en-US` (responder no idioma do sistema mesmo que o texto da Receita diga outra coisa, como usar "Ver o app" e "Salvar no repositório", iniciar o app quando pedido (sujeito à política), a cada mensagem da pessoa consultar `~/.craftero/last-save.txt` (se indicar `conflict`, oferecer mesclar `origin/main` e mostrar o resultado) e `~/.craftero/last-publication-error.txt` (se existir, propor a correção), ler `~/.craftero/agent-notice.txt`, não revelar o conteúdo de `/run/craftero/*`); recebe o idioma como parâmetro (padrão `pt-BR`)
- [X] T039 [US1] Atualizar `internal/workspaces/mounts.go` (`PrepareMounts`) para montar os arquivos gerados por agente em `/run/craftero/` (somente leitura; `ai-key` com `0600`, dono `craftero`) e o AGENTS.md composto de T038 (e o arquivo de projeto vazio somente leitura, se T004 o exigir); `CleanupRunDir` continua removendo tudo ao parar
- [X] T040 [US1] Atualizar `internal/workspaces/service.go` (`start`): resolver a chave de IA (`s.AIKeys.Resolve`) e chamar o `Render` do agente quando `kind=chat`; manter o ramo atual do Zoo Code intacto; o segredo nunca vai para `Env`; `CRAFTERO_AGENT` já vem de `cfg.Agent`; ao ligar o ambiente, chamar `SyncErrorFile` de T046 para sincronizar `~/.craftero/last-publication-error.txt` com a última publicação (inclusive a que falhou com o ambiente desligado)
- [X] T041 [P] [US1] Criar `internal/workspaces/compat.go` (`CheckAgentKey(agent AgentSpec, key *aikeys.AI, hasKey bool) (reason string, ok bool)`): chave ausente nos agentes `chat` → `key_missing`; `aikeys.Kind(BaseURL)` (T022) fora de `KeyKinds` → `key_unsupported`; `ContextWindow` > 0 e menor que `MinContext` → `context_small`; suporte a ferramentas do modelo não é detectável e fica fora (R12)
- [X] T042 [US1] Em `Service.Open` (`internal/workspaces/service.go`), chamar T041 antes de ligar: falha devolve `409 agent.incompatible` com `params.reason`, cria o alerta `agent.incompatible` (sem duplicar o não lido, já tratado por `internal/alerts`) e **não** liga o ambiente; falha ao iniciar (prazo ou imagem não baixada) cria `agent.start_failed`; preencher `agent`, `ui` e `preview` do `OpenResult`
- [X] T043 [US1] Criar `internal/workspaces/actions.go` com `Changes` (compara com `origin/main`: `git diff --name-status origin/main` mais os arquivos novos → `[{path,status}]`, `count` e `ahead`, `status` em `added`, `modified`, `deleted`) e `Save` (`git add -A`, `git commit` com a mensagem de `internal/i18n` no idioma do sistema, `git fetch` e `git push` **somente em avanço rápido**; se `origin/main` avançou, **não mescla**: devolve `repo.conflict` e o trabalho fica preservado no commit local; sem mudanças → `nothing`; rede → `repo.unreachable`), via `Runtime.ExecOutput` como `craftero`, argumentos em lista (sem `sh -c`) e exigindo o bloqueio de edição de quem chama; auditar `workspace.save` com `files` e `result`; gravar o resultado (`pushed`, `conflict` ou `unreachable`, sem conteúdo de arquivos) em `~/.craftero/last-save.txt` por `exec`; `Changes` devolve também `notice` (o código lido de `~/.craftero/agent-notice.txt`, por exemplo `state_reset`, ou vazio)
- [X] T044 [US1] Em `internal/workspaces/actions.go`, adicionar `Preview`: (1) sonda TCP a `Addr(app.ID)` com a porta `preview_port`; (2) se fechada e houver `start_command`, executa por `exec` destacado como `craftero` com saída em `~/.craftero/preview.log` e PID em `~/.craftero/preview.pid` (PID vivo → não inicia de novo), substituindo `{{preview.port}}` e `{{preview.basePath}}`; (3) devolve `starting` até a porta abrir, `failed` após o prazo de 60 s e `unconfigured` sem comando e com o app parado; auditar `workspace.preview`
- [X] T045 [US1] Estender `internal/proxy/proxy.go` com a rota `/w/{slug}/preview/…` (HTTP e WebSocket): mesmas checagens do editor (sessão, área, bloqueio, ambiente ligado); encaminha para `{contêiner}:{preview_port}` sem o prefixo `/w/{slug}/preview`; aplica os cabeçalhos de T028; remove o cookie de sessão; reescreve `Origin: null` para o `Host`; chama `noteActivity` em toda requisição (sem a exceção de arquivos estáticos); erro do app (`502`/`503`) responde uma página simples que leva a `/preview/{id}`; garantir em `internal/api/security_middleware.go` que a rota `/w/` continua fora da CSP do Craftero
- [X] T045b [US1] Estender `internal/proxy/proxy.go` (agentes `chat`, decisão do G1 em `research.md`): para respostas `text/html` do agente, reescrever `src="/` e `href="/` para `/w/{slug}/`, remover a CSP e injetar no início do `<head>` o script de `internal/proxy/chatshim.js` (embutido), que prefixa com `/w/{slug}` os caminhos absolutos de mesma origem em `fetch`, `XMLHttpRequest.open`, `EventSource` e `WebSocket` e tira o prefixo da URL com `history.replaceState`; reescrever `url(/` em `text/css`; pedir ao agente `Accept-Encoding: identity` nessas respostas; demais respostas e WebSockets passam sem alteração; limitação conhecida (`research.md`, G1): recarregar o quadro do agente por dentro carrega a raiz do Craftero (bloqueada por `X-Frame-Options`), então a SPA não tenta recuperar esse caso; teste Go em `internal/proxy` com um upstream falso e teste Playwright que abre a imagem real do OpenCode e falha se houver requisição fora do prefixo ou a hosts externos (repetido a cada atualização da versão fixada)
- [X] T046 [P] [US1] (feito como `OnFinished` em `publications.Service` e `SyncPublicationError`/`PublicationState` em `internal/workspaces/actions.go`) Criar o estado simples da publicação: em `internal/publications` expor `Latest(ctx, orgID, appID)` → `queued`, `building`, `live` ou `failed` (mapeando o `stage` e o `state` existentes) e `SyncErrorFile(ctx, orgID, appID)`, que grava o trecho do erro **já mascarado** em `~/.craftero/last-publication-error.txt` por `exec` quando a última publicação falhou e apaga o arquivo quando deu certo; chamar quando uma publicação termina com o ambiente ligado e, ao ligar o ambiente, a partir de T040; só o trecho que a spec 002 já mascara
- [X] T047 [US1] Registrar as rotas de `contracts/api.md` em `internal/api/workspace_handlers.go`: `GET /api/v1/my/apps/{id}/changes`, `POST .../save`, `POST` e `GET .../preview`, `GET .../publication`, todas com `Auth` e o bloqueio de edição; códigos de erro novos (`repo.conflict`, `repo.unreachable`, `repo.nothing_to_save`, `preview.unconfigured`, `preview.failed`, `agent.incompatible`) em `internal/api/apierr`

### Implementation for User Story 1 — frontend

- [X] T048 [P] [US1] Atualizar `web/src/pages/RecipesPage.ts`, `web/src/api/types.ts` e `web/src/i18n/pt-BR.json`: a lista de agentes passa a ter Zoo Code, GitHub Copilot, OpenCode e OpenHands (este só aparece após T005) cada um com a descrição curta em linguagem simples (`recipes.agent.<id>` e `recipes.agent.<id>.desc`); campo `previewPort` ao lado de "Comando de início" (`recipes.start_command`); os controles só do Zoo Code continuam só para o Zoo Code
- [X] T049 [US1] Estender `pageHeader` em `web/src/components/full-page.ts` para aceitar uma lista de ações, e em `web/src/pages/EditorFramePage.ts` mostrar, quando `ui=chat`, na barra fina ao lado do "Voltar": **Ver o app**, **Salvar no repositório** (abre um painel leve com o resumo de `GET .../changes` e o botão de confirmar) e o chip do estado da publicação (consulta `GET .../publication` a cada 5 s por até 10 min depois de um envio); no conflito mostrar o aviso e o botão "Copiar pedido para a IA" com o texto pronto; chamar `GET .../changes` uma vez quando o ambiente fica pronto e mostrar o aviso do campo `notice` (`agent.notice.<código>`) quando vier preenchido; a falha de início mostra a mensagem simples com **"Tentar de novo"**; nada é inserido dentro do iframe do agente; botões com `@material/web` em tema escuro
- [X] T050 [P] [US1] Criar `web/src/pages/PreviewPage.ts` e registrar a rota `/preview/{id}` em `web/src/router.ts`: chama `POST /api/v1/my/apps/{id}/preview`, mostra o andamento em linguagem simples, e com o app no ar troca para `/w/{slug}/preview/`; mensagens de `unconfigured` ("peça à IA que inicie o app") e `failed` por i18n; "Ver o app" abre `/preview/{id}` com `window.open(..., '_blank', 'noopener,noreferrer')`
- [X] T051 [P] [US1] Acrescentar a `web/src/i18n/pt-BR.json` todos os textos novos (barra, painel de resumo, estados da publicação, conflito, prévia, `agent.incompatible` com os três motivos, descrições dos agentes, alertas `alert.agent_incompatible` e `alert.agent_start_failed`, aviso `agent.notice.state_reset` e o texto pronto do pedido de mesclagem do botão "Copiar pedido para a IA"), sem texto fixo no código
- [X] T052 [P] [US1] Test: `tests/e2e/chat_agent.spec.ts` (Playwright + axe-core) cobrindo abrir o OpenCode, barra com as três ações, resumo e salvar, prévia em janela nova e negação sem sessão; sem violações WCAG AA na barra, no painel e na `PreviewPage`; e `web/tests` para `PreviewPage` e as ações da barra; rodar também axe-core na interface própria do OpenCode (versão fixada) e registrar cada lacuna como exceção documentada em `docs/release-checklist.md` (FR-027)
- [X] T053 [US1] Test (medido em `docs/release-checklist.md`, seções 2 e 2b; o ambiente `opencode` foi medido como processo, sem Docker): medição antes da entrega do MVP em `tests/memory`: registrar a memória do plano de controle sem ambientes ligados (abaixo de 512 MB, SC-006) e a de um ambiente `opencode` em operação, com o resultado em `docs/release-checklist.md` (a constituição exige a medição antes de cada entrega)

**Checkpoint**: US1 completa e testável sozinha (roteiros 2, 3 e 4 do quickstart)

---

## Phase 4: User Story 2 - Admin escolhe OpenHands como agente da Receita (Priority: P2)

**Goal**: apps de uma Receita com OpenHands abrem na interface do agente autônomo, executando comandos só dentro do ambiente.

**Independent Test**: criar uma Receita com `openhands`, abrir um app e pedir uma tarefa que instale uma dependência e inicie o app; confirmar o isolamento (roteiro 8, item 2).

**Depende de**: US1 (barra, ações, compatibilidade, AGENTS.md) e do portão **T005**; sem T005 aprovado, esta fase não começa.

### Tests for User Story 2 ⚠️

- [ ] T054 [P] [US2] Test: contrato do gerador do OpenHands em `internal/workspaces/agentcfg_test.go`: `safe` gera confirmação de toda ação e `full` sem confirmação; `deny` vira "sempre confirmar"; o segredo só em `ai-key` (`0600`); nada de variável de ambiente
- [ ] T055 [P] [US2] Test: isolamento em `tests/integration/openhands_isolation_test.go`: da imagem `-openhands` em execução, o agente não vê `/var/run/docker.sock`, não alcança `http://{craftero}:8080` nem a rede de outro app (SC-004)

### Implementation for User Story 2

- [ ] T056 [US2] Criar `workspace-image/Dockerfile.openhands` com a versão fixada em T005 (`ARG OPENHANDS_VERSION`), runtime Python e interface do projeto, usuário `craftero` (uid 1000), **sem code-server e sem cliente do Docker**, `EXPOSE 13337`, `LABEL craftero.image="1"`
- [ ] T057 [US2] Criar `workspace-image/entrypoint-openhands.sh`: carrega `lib/common.sh`, converte `CRAFTERO_LOCALE` no idioma do agente, inicia o OpenHands no modo de execução local em `0.0.0.0:13337` com a pasta de trabalho `/home/craftero/{app}`, lê `/run/craftero/openhands.toml` e `/run/craftero/ai-key`, estado em `~/.openhands` (se a nova versão não ler o estado gravado, não apaga nada: move para `*.bak` e grava o código `state_reset` em `~/.craftero/agent-notice.txt`), encerra no `SIGTERM`; validar com `bash -n`
- [ ] T058 [US2] Adicionar o gerador do OpenHands em `internal/workspaces/agentcfg.go` (`openhands.toml` com o modelo da chave, o modo de confirmação traduzido da política e o tema escuro (obrigatório, FR-027), conforme T005) e registrar como `Render` do agente `openhands` em `internal/recipes/agents.go` com `ReadyPath` medido em T005, `ActionAudit = "files"` (até a captura de comandos ser confirmada, V3) e `KeyKinds` conforme G5; aplicar a mitigação de precedência de `research.md` R6 se T005 a exigir
- [ ] T059 [P] [US2] Acrescentar a imagem `craftero-workspace-openhands` à matriz `include` de `.github/workflows/workspace-image.yml` (T019) e documentar a memória medida em T005 e a recomendação de `resources` da Receita na descrição do agente (`recipes.agent.openhands.desc`) em `web/src/i18n/pt-BR.json`
- [ ] T060 [US2] Test: `tests/memory` estendido: registrar a memória de um ambiente `openhands` em operação e conferir que cabe no limite de `resources` da Receita de referência; confirmar que o estouro de memória ou de disco do ambiente gera o aviso existente (card de disco e alertas) sem perda de dados; o plano de controle sem ambientes ligados continua abaixo de 512 MB (SC-006); rodar também axe-core na interface própria do OpenHands (versão fixada) e registrar cada lacuna como exceção documentada em `docs/release-checklist.md` (FR-027)

**Checkpoint**: US2 completa se T005 aprovado; senão o agente fica fora da lista (FR-001 da spec e `plan.md`, R5)

---

## Phase 5: User Story 3 - Admin troca o agente de uma Receita sem perder trabalho (Priority: P2)

**Goal**: criar uma versão da Receita com outro agente e aplicá-la a um app, a vários ou a todos, sem perder arquivos, com auditoria e aviso prévio de chave incompatível.

**Independent Test**: roteiro 5 de `quickstart.md`.

**Depende de**: US1 (agente `opencode` e `compat.go`).

### Tests for User Story 3 ⚠️

- [X] T061 [P] [US3] Test (feito em `internal/apps/recipe_update_test.go`): `internal/apps/recipe_update_test.go`: salvar uma versão com outro `agent` não altera nenhum app; `Apply` aponta um app para a versão, audita `app.recipe` com `fromAgent`, `toAgent`, `fromVersion` e `toVersion` e vale só na próxima abertura (janela aberta não é interrompida)
- [X] T062 [P] [US3] Test (feito em `internal/api/admin_handlers_test.go`): `internal/api/apps_handlers_test.go` para `POST /api/v1/apps/{id}/recipe/check`: devolve `agent.key_unsupported`, `agent.key_missing` e `agent.context_small` por app; os avisos não bloqueiam `POST .../recipe`; exige `Admin` (usuário comum recebe 403 também em `POST /api/v1/recipes/{id}/versions` e em `POST /api/v1/apps/{id}/recipe`, FR-020)

### Implementation for User Story 3

- [X] T063 [US3] Atualizar `internal/apps/recipe_update.go` (`Apply`): ler o `agent` das versões de origem e destino (`recipes.ParseEditorConfig`) e incluí-los, com as versões, nos detalhes da auditoria `app.recipe`
- [X] T064 [US3] (o verificador está em `internal/api/recipes_check_handlers.go`; `RecipeUpdater.Check` reaproveita as regras de `Apply`) Implementar a verificação prévia em `internal/api/apps_handlers.go`: `POST /api/v1/apps/{id}/recipe/check` (`Admin`), corpo `{ "recipeId" }`, resposta `{ "warnings":[{"code","params"}] }` usando `internal/workspaces/compat.go`; erros `recipe.unavailable` e `recipe.incompatible` como em `Apply`
- [X] T065 [US3] Estender `web/src/pages/AppsPage.ts` (que já tem `selected`, `bulkBusy` e a troca de Receita de um app por `POST /api/v1/apps/${a.id}/recipe`) com a ação em lote "Aplicar versão da Receita": para cada app selecionado chama `recipe/check`, mostra os avisos por app, pede a confirmação do admin e aplica com `POST .../recipe`; textos em `web/src/i18n/pt-BR.json`
- [X] T066 [P] [US3] Test (cobre o lote, os avisos e a confirmação; a volta ao agente anterior fica garantida por pastas de estado separadas por agente nos entrypoints, sem teste de navegador): `tests/e2e/agent_switch.spec.ts`: criar a versão com `opencode`, aplicar a um app e depois aos demais em lote, ver o aviso de chave e voltar o app ao agente anterior recuperando a conversa (verificar as pastas de estado de `data-model.md`)

**Checkpoint**: US3 completa e testável sozinha (roteiro 5)

---

## Phase 6: User Story 5 - Admin define o idioma do sistema (Priority: P2)

**Goal**: o admin escolhe `pt-BR` ou `en-US` em Configurações e tudo (Craftero, interface e resposta da IA de todos os agentes) segue o idioma.

**Independent Test**: roteiro 7 de `quickstart.md`. Depende só da Fase 2 (inclui T021): T067 a T070 e T073 a T075 são independentes das histórias de agente; **T071 e T072 editam `internal/workspaces/service.go` e `workspace-image/entrypoint.sh`** (os mesmos arquivos da US1), então devem ser feitos depois de T040 ou, se antes, aplicados só ao IDE e completados quando a US1 chegar.

### Tests for User Story 5 ⚠️

- [X] T067 [P] [US5] Test: `internal/settings/settings_test.go`: `language` aceita só `pt-BR` ou `en-US`, o padrão é `pt-BR` e a ausência no JSON antigo vale `pt-BR`; `PUT /api/v1/settings` com valor inválido devolve `settings.invalid` e a troca gera `settings.language` (teste em `internal/api/admin_handlers_test.go`)
- [X] T068 [P] [US5] Test: `web/tests/i18n.test.ts`: falha se uma chave existir só em `pt-BR.json` ou só em `en-US.json`; chave ausente no idioma atual cai para `pt-BR`

### Implementation for User Story 5

- [X] T069 [US5] Adicionar `Language string` (`pt-BR` ou `en-US`, padrão `pt-BR`) a `internal/settings/settings.go` (`Settings`, `Defaults()` e `normalize`, erro por `FieldError`); validar e auditar `settings.language` com `from` e `to` em `internal/api/connections_handlers.go` (`PUT /api/v1/settings`, só `Admin`)
- [X] T070 [P] [US5] Devolver `language` em `GET /api/v1/me` (handler de `Me` em `internal/api/auth_handlers.go` ou `users_handlers.go`) lendo as configurações da organização
- [X] T071 [US5] Usar o idioma da organização em `internal/workspaces/service.go` (`start`): `CRAFTERO_LOCALE` deixa de ser fixo `pt-BR`; `ZooSettings` recebe o idioma (`ZooLanguage`: `pt-BR` ou `en`) em vez do valor fixo. **Pendente em T038:** o apêndice de `agentsmd.go` e a mensagem de commit de `actions.go` ainda não existem e já devem nascer com `i18n.T(lang, ...)` (T021)
- [X] T072 [US5] Atualizar `workspace-image/entrypoint.sh` para converter `CRAFTERO_LOCALE` no idioma do code-server (`argv.json`); remover o `lang=pt-br` fixo da URL do iframe em `web/src/pages/EditorFramePage.ts` usando o idioma atual (os entrypoints do OpenCode e do OpenHands já convertem o idioma em T036 e T057)
- [X] T073 [US5] Criar `web/src/i18n/en-US.json` com todas as chaves de `web/src/i18n/pt-BR.json` (cerca de 800) traduzidas, registrar o catálogo em `web/src/main.ts` com `registerCatalog('en-US', ...)` e chamar `setLocale(me.language)` depois de `fetchMe` em `web/src/app.ts`; antes do login continua valendo `navigator.language`
- [X] T074 [P] [US5] Adicionar a seção de idioma em `web/src/pages/SettingsPage.ts` (lista com `pt-BR` e `en-US`, só admin), textos em `web/src/i18n/pt-BR.json` e `en-US.json`, e tipos em `web/src/api/types.ts` (`Settings.language`, `Me.language`)
- [X] T075 [P] [US5] Test: `tests/e2e/language.spec.ts`: trocar para `en-US`, ver o Craftero em inglês e o code-server aberto em inglês, voltar para `pt-BR`; confirmar a auditoria `settings.language` e que uma janela já aberta não é interrompida

**Checkpoint**: US5 completa e testável sozinha (roteiro 7)

---

## Phase 7: User Story 4 - Admin enxerga e controla o uso dos novos agentes (Priority: P3)

**Goal**: as regras dos agentes atuais (acesso por área, bloqueio, inatividade, auditoria) valem para os novos, e o admin vê o agente de cada Receita e app e as lacunas de auditoria.

**Independent Test**: roteiro 8 de `quickstart.md`.

**Depende de**: US1.

### Tests for User Story 4 ⚠️

- [X] T076 [P] [US4] Test (feito em `tests/integration/agent_audit_test.go`, junto com o T077): `tests/integration/chat_agent_governance_test.go`: fora da área → negado; segundo usuário → `workspace.in_use`; o desligamento por inatividade ocorre no prazo, e qualquer requisição à prévia (registrada no máximo a cada 5 s) conta como atividade, enquanto uma janela de prévia parada não impede o TTL
- [X] T077 [P] [US4] Test (o caso de `ActionAudit=files` fica com o OpenHands, T054/T058, que ainda não tem gerador): `tests/integration/agent_audit_test.go`: ao salvar e ao fechar a última janela grava `agent.changes` (app, pessoa, agente, caminhos e contagem, **sem conteúdo**); com um `agent-actions.jsonl` de teste grava `agent.action` sem o valor da chave de IA nem padrões `Authorization` e `token`; a conversa nunca é lida

### Implementation for User Story 4

- [X] T078 [US4] (feito em `internal/workspaces/agentaudit.go`; o plugin só tem o gancho `before`, então `agent.action` não traz `exitCode`) Em `internal/workspaces` (`windows.go` `settle` e `actions.go` `Save`), registrar `agent.changes` rodando `git status --porcelain` no ambiente (sem ler conteúdo) e, para agentes com `ActionAudit = "full"`, ler e esvaziar `~/.craftero/agent-actions.jsonl`, filtrar segredos (o valor da chave resolvida e os padrões `Authorization` e `token`) e gravar `agent.action` com `command`, `exitCode` e hora
- [X] T079 [US4] Confirmar e ajustar em `internal/proxy/proxy.go` e `internal/workspaces/windows.go` que a rota `preview/` chama `noteActivity` (no máximo a cada 5 s, sem exceção de estáticos) e que a janela de prévia **não** é uma `window_sessions`, só atividade; cobrir com T076
- [X] T080 [P] [US4] Mostrar o agente de cada Receita em `web/src/pages/RecipesPage.ts` e de cada app em `web/src/pages/AppsPage.ts`, e na tela da Receita avisar quando o agente tem `ActionAudit = "files"` ("os comandos da IA não são registrados"), com textos em `web/src/i18n/pt-BR.json` e `en-US.json`
- [X] T081 [P] [US4] Rotular as ações novas (`workspace.save`, `workspace.preview`, `agent.changes`, `agent.action`, `settings.language`) na tela de Auditoria (`web/src/pages/AuditPage.ts` e `web/src/i18n`), mostrando "fora do Craftero" apenas onde já se aplica
- [X] T082 [P] [US4] Mostrar os alertas `alert.agent_incompatible` (com o motivo, como `alert.app_login_reason.*` já é tratado) e `alert.agent_start_failed` em `web/src/pages/AlertsPage.ts`, com textos em `web/src/i18n/pt-BR.json` e `en-US.json`

**Checkpoint**: todas as histórias funcionam de forma independente

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: melhorias que afetam várias histórias e validações finais

- [X] T083 [P] Atualizar `deploy/README.md` (novas variáveis `CRAFTERO_WORKSPACE_IMAGE_OPENCODE` e `CRAFTERO_WORKSPACE_IMAGE_OPENHANDS`, regra de derivação do nome, idioma do sistema) e `deploy/compose.coolify.yaml` se as variáveis precisarem de valor padrão (o Coolify não aceita variável em branco)
- [X] T084 [P] Atualizar `docs/release-checklist.md` (feito, exceto o resultado do teste de usabilidade do roteiro 10, que depende de pessoas, e a medição do OpenHands, bloqueado por T005): com a medição de memória por agente, as imagens publicadas, as exceções de acessibilidade e de idioma das interfaces de terceiros (FR-017, FR-027), o resultado dos portões G1 a G5 e o resultado do teste de usabilidade (quickstart, roteiro 10)
- [X] T085 Atualizar `specs/001-workspace-governance-platform/contracts/workspace-runtime.md` apontando para a emenda de `specs/003-openhands-opencode-support/contracts/workspace-runtime.md` e corrigindo a omissão do `deploy-key` na tabela de montagens
- [X] T086 Revisão de segurança (resultado em `research.md`; achou e corrigiu a prévia agindo como a pessoa por `Origin: null`): nenhuma rota `GET` da API altera estado (porque a prévia pode navegar a rotas por `GET` com o cookie `SameSite=Lax`); o segredo da chave de IA só em arquivo `0600`; nada em logs, erros ou auditoria; argumentos de `exec` em lista; documentar o resultado em `research.md`
- [X] T087 Test (118 MB no plano de controle em 2026-10-09; repetir quando o OpenHands entrar): `tests/memory` e a medição de SC-006 depois de todas as fases; registrar o resultado em `docs/release-checklist.md`
- [ ] T088 Executar os roteiros (parcial: resultado em `quickstart.md`, "Resultado da execução"; faltam Docker e o teste de usabilidade com pessoas) de `specs/003-openhands-opencode-support/quickstart.md` (1 a 10, inclusive o teste de usabilidade de SC-001 e SC-008) e registrar o resultado; atualizar a nota final de `specs/003-openhands-opencode-support/checklists/requirements.md` (a prévia agora está no escopo)
- [X] T089 Rodar `go build ./...`, `go vet ./...`, `go test ./...`, `make lint` e os testes do frontend e do Playwright; corrigir o que falhar

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup/Gates (Phase 1)**: T002 e T004 bloqueiam a US1; T003 bloqueia T007 e T045; T004 bloqueia T037; T005 bloqueia a US2 inteira; T006 bloqueia T043 e T044; T001 já está concluída
- **Foundational (Phase 2)**: depende dos portões que citam as suas tarefas; **bloqueia** todas as histórias
- **User Stories (Phase 3+)**: dependem da Fase 2
  - **US1 (P1)**: MVP; sem dependência de outras histórias
  - **US5 (P2)**: independente das histórias de agente, exceto T071 e T072 (veja a nota na própria fase); pode rodar em paralelo com a US1 nas demais tarefas
  - **US2 (P2)**: depende da US1 e de T005
  - **US3 (P2)**: depende da US1 (`opencode` e `compat.go`)
  - **US4 (P3)**: depende da US1
- **Polish (Phase 8)**: depende das histórias desejadas

### Dependências na Fase 2

- T014 depende de T008, T010 e T013; T016 depois de T014 (mesmo arquivo); T017 depois de T015
- T021 (`internal/i18n`) é pré-requisito de T038 e T043 (mensagem de commit); T022 (`aikeys.Kind`), de T041

### Dependências dentro da US1

- Testes (T024 a T034) antes da implementação
- Imagem (T035, T036) e gerador (T037) antes de T040; T037 e T038 antes de T039
- T041 antes de T042; T043 e T044 antes de T047; T045 e T047 antes de T050 (a página só funciona com a rota); T047 também antes de T049 (a barra usa as rotas)
- T046 antes de T040 (a função `SyncErrorFile`) e antes de T049 (o chip da publicação); T048 e T051 antes de T049 e T050
- T053 (medição) antes de considerar o MVP entregue

### Parallel Opportunities

- Fase 2: T008, T010, T012, T013, T018, T019, T020, T021, T022 e T023 em paralelo (arquivos diferentes), respeitando T009 depois de T008 e T014 depois de T008, T010 e T013
- US1: todos os testes T024 a T034 em paralelo; T035, T038, T041, T046, T048, T050, T051 e T052 em paralelo
- US5 (menos T071 e T072) em paralelo com a US1 (equipe diferente)

---

## Parallel Example: User Story 1

```text
# Todos os testes juntos:
Task: "Test: contrato do gerador do OpenCode em internal/workspaces/agentcfg_test.go"       (T024)
Task: "Test: internal/workspaces/agentsmd_test.go"                                          (T025)
Task: "Test: internal/workspaces/compat_test.go"                                            (T026)
Task: "Test: contrato de changes/save/preview/publication em tests/contract/..."            (T027)
Task: "Test: contrato da rota preview/ em internal/proxy/preview_test.go"                   (T028)
Task: "Test: isolamento da prévia em tests/e2e/preview_isolation.spec.ts"                   (T033)

# Depois, em paralelo (arquivos diferentes):
Task: "Criar internal/workspaces/agentsmd.go"                                               (T038)
Task: "Criar internal/workspaces/compat.go"                                                 (T041)
Task: "Atualizar web/src/pages/RecipesPage.ts e pt-BR.json"                                 (T048)
Task: "Criar web/src/pages/PreviewPage.ts"                                                  (T050)
```

---

## Implementation Strategy

### MVP First (US1)

1. Fase 1: portões T002, T003, T004 e T006 (OpenCode e prévia); T001 já concluída
2. Fase 2: Foundational (T007 a T023) e conferir que os agentes atuais seguem idênticos (T023)
3. Fase 3: US1 em três cortes, validando cada um: (a) abrir e conversar (T024 a T026, T029 a T032, T035 a T042); (b) resumo e salvar com publicação (T027, T043, T046, T047, T049); (c) prévia (T028, T033, T034, T044, T045, T050); fechar com T052 e T053
4. **Parar e validar** com os roteiros 2, 3 e 4 do `quickstart.md`

### Incremental Delivery

1. US1 → MVP (OpenCode com salvar e prévia)
2. US5 (idioma) em paralelo, independente
3. US3 (troca de agente e lote)
4. US4 (governança e auditoria completa)
5. US2 (OpenHands) só depois de T005 aprovado

### Riscos e pontos de decisão

- **T002 (G1)** falhou: o OpenCode é adiado e a spec é reaberta para decidir um endereço próprio por ambiente (R de `plan.md`)
- **T003 (G3)** falhou: reabrir a pergunta de isolamento da prévia; não aceitar o risco em silêncio
- **T004** mostrou que a configuração do projeto sobrepõe a política: aplicar a mitigação de `research.md` R6 em T037 e T039 antes de seguir
- **T005 (G2)** falhou: o OpenHands fica fora da lista e a US2 é adiada
- **T004 ou T005** mostrou que o agente não permite tema escuro: o agente não é liberado (a constituição o exige; só uma emenda mudaria isso)
