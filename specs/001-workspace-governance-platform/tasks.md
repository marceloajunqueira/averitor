---

description: "Lista de tarefas do Averitor: Plataforma de Governança de Workspaces"
---

# Tasks: Plataforma de Governança de Workspaces (Averitor)

**Input**: documentos de design em `/specs/001-workspace-governance-platform/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição (Fluxo de Desenvolvimento e Qualidade) exige testes de integração para cada
etapa de provisionamento e cada adaptador de provedor, medição do orçamento de memória e verificação de acessibilidade.
Por isso este arquivo inclui só esses testes obrigatórios, marcados como "Test". Demais testes de unidade são opcionais.

**Organization**: tarefas agrupadas por user story. As três histórias P1 (US3, US1, US2) estão ordenadas por dependência
(Receita → criar app → trabalhar no app); juntas formam o MVP.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US9 conforme spec.md (US1 Criar app; US2 Trabalhar com IA; US3 Receitas; US4 Login e acesso; US5 Organizar;
  US6 TTL; US7 Interface/marca; US8 GitHub; US9 Segredos)

## Path Conventions

Aplicação web em um único repositório (ver plan.md): `cmd/`, `internal/`, `web/`, `workspace-image/`, `deploy/`, `tests/`.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: inicialização do projeto e estrutura básica

- [X] T001 Criar a estrutura de pastas do plano (`cmd/averitor/`, `internal/*`, `web/`, `workspace-image/`, `deploy/`, `tests/contract|integration|e2e|memory`) com arquivos `doc.go`/`.gitkeep`
- [X] T002 Inicializar o módulo Go (1.26) em `go.mod` com as dependências do plano (`github.com/moby/moby/client` (SDK atual do Docker, sucessor de `docker/docker`), `github.com/coreos/go-oidc/v3`, `golang.org/x/oauth2`, `modernc.org/sqlite`, `github.com/gorilla/websocket`; `github.com/zricethezav/gitleaks/v8` entra com a T115 (US9))
- [X] T003 [P] Inicializar o frontend em `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts` com Lit, `@material/web`, xterm.js e Vite
- [X] T004 [P] Configurar lint e formatação: `.golangci.yml`, `web/.eslintrc.cjs`, `web/.prettierrc`
- [X] T005 [P] Criar `Makefile` com alvos `build`, `test`, `web`, `image`, `lint`
- [X] T006 [P] Criar `.gitignore` e `.editorconfig` (excluir `/data`, `web/dist`, binários)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: infraestrutura central que DEVE existir antes de qualquer user story

**⚠️ CRITICAL**: nenhuma user story começa antes desta fase terminar

- [X] T007 Implementar a leitura e validação da configuração de instalação em `internal/config/config.go` (`AVERITOR_SECRET_KEY` de 32 bytes, `AVERITOR_BOOTSTRAP_ADMIN_EMAIL`, `AVERITOR_PUBLIC_URL`, `AVERITOR_DATA_DIR`, `AVERITOR_DATA_HOST_PATH` (caminho do `/data` no host, usado nos bind mounts), `AVERITOR_WORKSPACE_UID` (padrão 1000), OIDC issuer/client, endereço do Docker)
- [X] T008 Implementar o acesso SQLite em `internal/db/db.go` (modo WAL, uma conexão de escrita com fila, migrações embutidas com `go:embed`)
- [X] T009 Criar a migração `internal/db/migrations/0001_core.sql` com `orgs`, `org_settings`, `users` (`email` único por organização; `role` em `admin|user`), `areas` (`slug` único), `area_members`, `area_mirrors`, `folders`, `connections` (`kind` em `repo|publisher|identity`; `provider` em `gitea|github|coolify|oidc`; segredos só em `credentials_enc`), `sessions`; toda tabela de negócio com `org_id`
- [X] T010 Criar a migração `internal/db/migrations/0002_apps.sql` com `recipes`, `recipe_versions` (com `image` e `start_command`), `recipe_areas`, `apps` (`name` em minúsculas, números, hífen e underscore, único por organização), `workspaces` (`data_path`, `network_name`, `state` em `preparing|stopped|starting|running|stopping|error`, 1:1 com o app), `window_sessions` (`kind` em `editor|terminal`), `workspace_locks`
- [X] T011 Criar a migração `internal/db/migrations/0003_ops.sql` com `provisioning_runs`, `provisioning_steps` (`state` em `pending|running|done|failed`), `alerts` (`kind` inclui `ai_key_invalid` e `disk_limit`), `scan_results`, `metrics_samples`, `audit_log`
- [X] T012 [P] Implementar a criptografia de segredos em repouso (AES-256-GCM) em `internal/secrets/secrets.go`
- [X] T013 [P] Implementar o contexto de organização em `internal/orgctx/orgctx.go` (uma organização semeada na instalação; todo acesso a dados exige `org_id`)
- [X] T014 [P] Implementar o formato de erro da API `{error:{code,params}}` e o catálogo de códigos em `internal/api/apierr/apierr.go` (pacote próprio para evitar ciclo de importação)
- [X] T015 [P] Implementar a trilha de auditoria (`Record`) em `internal/audit/audit.go`
- [X] T016 Implementar o provedor OIDC (`IdentityProvider`) em `internal/auth/oidc.go` com `go-oidc` e `oauth2`, usando o OIDC inicial das variáveis de instalação; Conexões `identity` cadastradas depois são adicionais
- [X] T017 Implementar sessões por cookie assinado com estado em SQLite em `internal/auth/session.go`
- [X] T018 Implementar os middlewares de autenticação e de perfil (`admin`, `user`) em `internal/auth/middleware.go`
- [X] T019 Implementar a criação do primeiro admin a partir de `AVERITOR_BOOTSTRAP_ADMIN_EMAIL` e a regra de que o último admin não pode ser rebaixado em `internal/users/users.go`
- [X] T020 [P] Implementar o repositório de áreas em `internal/areas/repo.go`
- [X] T021 [P] Implementar o repositório de Receitas e versões em `internal/recipes/repo.go`
- [X] T022 [P] Implementar o repositório de apps e workspaces em `internal/apps/repo.go`
- [X] T023 [P] Implementar o serviço de alertas do admin (criar, listar, marcar como lido, contador de não lidos) em `internal/alerts/alerts.go`
- [X] T024 Implementar o cliente Docker (criar e remover, ao iniciar e ao parar um ambiente, a rede `averitor-net-{appId}` com o Averitor conectado a ela; criar e remover o contêiner com bind mount de `/data/workspaces/{appId}` (usando `AVERITOR_DATA_HOST_PATH`); criar e remover o diretório do app com o dono do workspace (uid 1000) por um contêiner auxiliar de vida curta (root, só `CAP_CHOWN`, `CAP_DAC_OVERRIDE` e `CAP_FOWNER`, sem rede); exec, estatísticas, reconciliação por rótulos) em `internal/runtime/docker/client.go`
- [X] T025 Implementar o agendador em processo com tick de 15 s e registro de tarefas em `internal/scheduler/scheduler.go`
- [X] T026 Implementar o roteador HTTP, os middlewares e a entrega do frontend embutido em `internal/api/router.go`, `internal/api/auth_handlers.go` (login/callback/logout e `GET /api/v1/me`) e `cmd/averitor/main.go`
- [X] T027 [P] Implementar o esqueleto do frontend (roteador, cliente da API, carga de `/me`) em `web/src/main.ts` e `web/src/api/client.ts`
- [X] T028 [P] Implementar o tema escuro Material Design 3 por tokens em `web/src/theme/theme.css`
- [X] T029 [P] Implementar o carregador de i18n e o catálogo base `pt-BR` (todo texto por chave) em `web/src/i18n/index.ts` e `web/src/i18n/pt-BR.json`
- [X] T030 [P] Criar a imagem do Averitor em `deploy/Dockerfile` e o `deploy/compose.coolify.yaml` (diretório `/data`, `AVERITOR_DATA_HOST_PATH`, `docker-socket-proxy` restrito)

**Checkpoint**: fundação pronta; as user stories podem começar

---

## Phase 3: User Story 3 - Administrar Receitas (Priority: P1) 🎯 MVP

**Goal**: o admin define Receitas (origem do repositório, destino de publicação, AGENTS.md, estrutura inicial, editor, política
de aprovação, recursos) e as disponibiliza por área; configura conexões e o modelo de IA da organização.

**Independent Test**: criar uma Receita, disponibilizá-la a uma área e ver que só essa área a enxerga; a chave de IA aparece
mascarada; excluir uma Receita em uso é bloqueado (quickstart cenários 1 e 2, FR-007 a FR-013a).

### Tests for User Story 3

- [X] T031 [P] [US3] Test de integração das Receitas (versionar sem alterar apps existentes, disponibilização por área, exclusão bloqueada com `recipe.in_use`) em `tests/integration/recipes_test.go`

### Implementation for User Story 3

- [X] T032 [P] [US3] Implementar o serviço de conexões (CRUD, credenciais só de escrita, teste de conexão) em `internal/connections/service.go`
- [X] T033 [P] [US3] Implementar as configurações da organização, incluindo o modelo de IA (endereço, nome, chave criptografada, janela de contexto, suporte a imagens), validar a chave ao salvar com uma chamada de teste ao endpoint e aplicar os valores padrão da spec (TTL 4 h, inatividade da janela 60 min, carência 5 min, máximo de 20 ambientes ligados, auditoria 12 meses, métricas 7 dias) em `internal/settings/settings.go`
- [X] T034 [US3] Implementar o serviço de Receitas (criar, nova versão, áreas disponíveis, exclusão bloqueada com `recipe.in_use`, política de aprovação `safe` como padrão, `image` e `start_command` por versão) em `internal/recipes/service.go`
- [X] T035 [US3] Semear a Receita padrão na instalação (AGENTS.md baseado no do sistema anterior, arquivos iniciais Dockerfile/compose/`app.py`/`requirements.txt` (nunca `AGENTS.md`, que vem só da Receita), política `safe`, imagem padrão) em `internal/recipes/default/recipe.go`, `internal/recipes/default/agents.md` (minúsculo: o editor trata `AGENTS.md` como arquivo especial) e `internal/recipes/default/initial_files/`
- [X] T036 [US3] Implementar a atualização/troca de Receita de um app existente que altera só instruções da IA, configuração do editor, política de aprovação e recursos em `internal/apps/recipe_update.go` (FR-008)
- [X] T037 [US3] Implementar os endpoints de conexões, `GET/PUT /settings` (todos os campos de configuração), Receitas e `POST /apps/{id}/recipe` em `internal/api/recipes_handlers.go` e `internal/api/connections_handlers.go` (contracts/rest-api.md)
- [X] T038 [P] [US3] Criar a página de Receitas (lista, formulário, seleção de origem e destino, aviso de risco ao escolher aprovação automática total) em `web/src/pages/RecipesPage.ts`
- [X] T039 [P] [US3] Criar as páginas de conexões e de configurações do modelo de IA (chave mascarada) em `web/src/pages/ConnectionsPage.ts` e `web/src/pages/SettingsPage.ts`

**Checkpoint**: Receitas e conexões funcionam de forma independente

---

## Phase 4: User Story 1 - Criar um app a partir de uma Receita (Priority: P1) 🎯 MVP

**Goal**: o admin cria um app informando nome, área e Receita; a plataforma cria repositório, ambiente parado e publicação, com
etapas visíveis, idempotentes e retomáveis.

**Independent Test**: criar um app e ver as etapas concluírem em até 5 minutos, com repositório e domínio criados, ambiente
"Em pausa"; repetir/falhar e usar "Tentar de novo" sem duplicar (quickstart cenários 3 e 4, SC-001, SC-004).

### Tests for User Story 1

- [X] T040 [P] [US1] Test de contrato do adaptador Gitea contra servidor falso (cria, repete sem duplicar, falha e retoma, credencial inválida) em `tests/contract/gitea_test.go`
- [X] T041 [P] [US1] Test de contrato do adaptador Coolify contra servidor falso (projeto por área, app `{area}-{app}`, domínio, falha e repetição) em `tests/contract/coolify_test.go`
- [X] T042 [P] [US1] Test de integração do motor de provisionamento (cada etapa idempotente, retomada a partir da que falhou) em `tests/integration/provisioning_test.go`
- [X] T043 [P] [US1] Test de integração do limite de disco (acima do limite o agendador gera o alerta `disk_limit`) em `tests/integration/disk_limit_test.go`

### Implementation for User Story 1

- [X] T044 [P] [US1] Definir as interfaces `RepoProvider`, `Publisher` e `IdentityProvider` e os erros `provider.*` em `internal/providers/types.go` (contracts/provider-adapters.md)
- [X] T045 [P] [US1] Implementar o adaptador Gitea (`EnsureArea` com organização e equipe de escrita, `EnsureRepo` privado e ramo `main`, `SeedFiles`, `EnsureDeployKey`, `EnsureWebhook`, `FetchSnapshot`, `DeleteRepo`) em `internal/providers/repo/gitea/gitea.go`
- [X] T046 [P] [US1] Implementar o adaptador Coolify (`EnsureProject`, `EnsureApp` compose, `SetDomain`, `DeployHookURL`, `LatestDeployment`, `DeleteApp`) em `internal/providers/publisher/coolify/coolify.go`
- [X] T047 [US1] Implementar o motor de provisionamento (execução por workers, estado de etapas, saída por etapa sem segredos, retomada, alerta `provider_error` em falhas de adaptador) em `internal/provisioning/engine.go`
- [X] T048 [US1] Implementar as etapas `validar`, `repositorio`, `acesso`, `chave_implantacao` em `internal/provisioning/steps.go`
- [X] T049 [US1] Implementar as etapas `ambiente` (cria o diretório `/data/workspaces/{appId}` com o dono do workspace pelo cliente Docker e valida a imagem e os limites da Receita; o contêiner e a rede só são criados ao iniciar o ambiente), `publicacao`, `webhooks` (webhook de deploy para o destino e webhook de varredura para o Averitor), `primeira_publicacao` em `internal/provisioning/steps.go`
- [X] T050 [US1] Implementar o limite de disco da Receita por medição de uso pelo agendador (ambientes ligados a cada 5 minutos e ao parar), com alerta `disk_limit` e recusa de novo start acima do limite, sem derrubar ambiente em uso, em `internal/runtime/docker/disk_usage.go` e `internal/scheduler/disk_job.go`; a quota do sistema de arquivos fica como opção documentada, fora do Averitor
- [X] T051 [US1] Implementar o serviço de apps (validação do nome com a regex e unicidade por organização, sugestão de nome válido, geração do endereço `nome.sufixo`) em `internal/apps/service.go`
- [X] T052 [US1] Implementar o CRUD mínimo de áreas (criar e listar) em `internal/areas/service.go` para permitir escolher a área ao criar o app, mais os endpoints de membros (`PUT/DELETE /areas/{id}/members/{userId}`) e `GET /users` em `internal/api/users_handlers.go`, para que o MVP consiga adicionar users a áreas
- [X] T053 [US1] Implementar os endpoints `POST /apps`, `GET /apps`, `GET /apps/{id}`, `POST /apps/{id}/retry`, `GET /runs/{runId}`, e áreas em `internal/api/apps_handlers.go`
- [X] T054 [P] [US1] Criar a página de criar app (nome, área, Receita em listas; sem digitar área) em `web/src/pages/CreateAppPage.ts`
- [X] T055 [P] [US1] Criar a lista de apps do admin com progresso das etapas e "Tentar de novo" em `web/src/pages/AppsPage.ts`
- [X] T056 [US1] Adicionar as mensagens de erro e progresso em linguagem simples em `web/src/i18n/pt-BR.json` (`app.name_taken`, `provisioning.step_failed`, nomes das etapas)

**Checkpoint**: criar app funciona de forma independente e retomável

---

## Phase 5: User Story 2 - Trabalhar no app com IA e publicar (Priority: P1) 🎯 MVP

**Goal**: o user abre o ambiente pela lista, trabalha com a IA em português, o push dispara a publicação e o resultado aparece;
uma pessoa por vez no editor, com carência e takeover do admin.

**Independent Test**: abrir o ambiente, pedir uma alteração, salvar e ver o resultado da publicação; uma segunda pessoa vê
"Em uso por Fulano"; a autoria do commit é da pessoa real (quickstart cenários 6 a 9, FR-006a, FR-010, FR-016, FR-026a/b).

### Tests for User Story 2

- [X] T057 [P] [US2] Test de integração do bloqueio (aquisição, `workspace.in_use`, carência de 5 minutos, liberação, takeover) em `tests/integration/lock_test.go`
- [X] T058 [P] [US2] Test de integração da retomada com persistência (arquivos, abas, conversa e extensões instaladas pelo usuário mantidos entre parar e iniciar, com o contêiner removido e recriado; retomada em até 60 s) e do primeiro start com o AGENTS.md montado sem quebrar a obtenção do repositório, com o diretório do app pertencente ao uid do workspace, e do push por chave de implantação sem vínculo de conta (FR-017) em `tests/integration/persistence_test.go` (escrito; roda com `AVERITOR_TEST_DOCKER=1`, não executado no ambiente de desenvolvimento sem Docker)
- [X] T059 [P] [US2] Test de integração do isolamento de rede (um contêiner de outro app ou qualquer contêiner do servidor não alcança o editor nem o terminal; só o Averitor alcança) em `tests/integration/network_isolation_test.go`, e do bloqueio de novo start com o alerta `disk_limit` ativo em `tests/integration/disk_limit_start_test.go` (escrito; a parte de rede roda com `AVERITOR_TEST_DOCKER=1`; a de disco roda sempre)
- [X] T060 [P] [US2] Test e2e Playwright de abrir o ambiente como user e ver a lista com o estado da publicação em `tests/e2e/open_workspace.spec.ts` (escrito com Playwright em `tests/e2e`; não executado sem navegador instalado)

### Implementation for User Story 2

- [X] T061 [P] [US2] Criar a imagem do workspace (code-server, Zoo Code, pacote pt-BR, `git`, `ripgrep`, `jq`, ajustes de `workbench.html`, extensões baseline em `/opt/extensions`) em `workspace-image/Dockerfile` (não construída aqui: sem Docker)
- [X] T062 [P] [US2] Escrever o entrypoint que só renderiza a configuração, obtém o repositório na primeira vez com `git init`, `fetch` e `checkout` (tolera o AGENTS.md já montado e, se o repositório já rastrear `AGENTS.md`, usa `git update-index --skip-worktree` para evitar conflito) e inicia o code-server com `--extensions-dir` no diretório do app (registrando as extensões baseline de `/opt/extensions` em `extensions.json`), sem instalar nada, em `workspace-image/entrypoint.sh`
- [X] T063 [P] [US2] Escrever o wrapper de `git` que aplica a identidade do detentor do bloqueio em `workspace-image/git-identity-wrapper.sh`
- [X] T064 [US2] Implementar o gerador da configuração do Zoo Code a partir do modelo da organização e da política de aprovação (`safe` e `full`) em `internal/workspaces/zoo_settings.go`
- [X] T065 [US2] Implementar a montagem do AGENTS.md da Receita como arquivo somente leitura (`:ro`) e do arquivo de configuração 0600 no contêiner em `internal/workspaces/mounts.go`
- [X] T066 [US2] Implementar o serviço de workspace (abrir, iniciar se parado, verificação de capacidade `capacity.full` com alerta, gravação de `/home/averitor/.averitor/identity`, verificação de que o usuário pertence à área do app, recusa do start com o alerta `disk_limit` ativo, criação da rede e do contêiner do app e conexão do Averitor à rede ao iniciar) em `internal/workspaces/service.go`
- [X] T067 [US2] Implementar o serviço de bloqueio do editor (dono, carência configurável com padrão de 5 minutos, liberação, takeover do admin com aviso) em `internal/workspaces/lock.go`
- [X] T068 [US2] Implementar as sessões de janela e o heartbeat (15 s; fechada após 45 s) e o registro de `last_activity_at` em `internal/workspaces/windows.go`
- [X] T069 [US2] Implementar o proxy por caminho do editor (HTTP e WebSocket, remoção de prefixo, verificação de sessão, de que o usuário pertence à área e do bloqueio, e registro de atividade a partir de requisições e quadros de WebSocket úteis) em `internal/proxy/proxy.go`
- [X] T070 [US2] Implementar o receptor de webhook `POST /hooks/repo/{provider}/{appId}` e a consulta do resultado da última publicação em `internal/api/hooks_handlers.go` e `internal/apps/publication_status.go`, gerando o alerta `publication_failed` quando a publicação falha
- [X] T071 [US2] Implementar os endpoints `GET /my/apps` e `POST /my/apps/{id}/open` em `internal/api/my_handlers.go`
- [X] T072 [P] [US2] Criar a tela do user (lista de ambientes com estado, "Em uso por Fulano" e resultado da publicação; só abrir) em `web/src/pages/MyAppsPage.ts`
- [X] T073 [P] [US2] Criar a moldura do editor com o heartbeat de 15 s e o aviso "O administrador assumiu este ambiente" em `web/src/pages/EditorFramePage.ts`
- [X] T074 [US2] Implementar o endpoint de takeover e de liberação manual do bloqueio para o admin em `internal/api/workspace_handlers.go`

**Checkpoint**: o fluxo P1 completo (Receita → criar → trabalhar → publicar) funciona; MVP validável

---

## Phase 6: User Story 4 - Login único e acesso por área (Priority: P2)

**Goal**: login corporativo com domínios autorizados, criação automática do usuário sem áreas, acesso por área e revogação em
até 5 minutos.

**Independent Test**: conta de domínio autorizado entra e vê "Nenhuma área de trabalho"; ao adicioná-la a uma área ela vê os
apps; ao removê-la o acesso cai em até 5 minutos (quickstart cenário 5, FR-014a/b, FR-015b/c, FR-018).

### Tests for User Story 4

- [X] T075 [P] [US4] Test de integração do primeiro login (domínio recusado, usuário criado sem áreas) em `tests/integration/login_test.go`
- [X] T076 [P] [US4] Test de integração da revogação de acesso em até 5 minutos (remover da área desconecta a sessão e remove a equipe no Gitea) em `tests/integration/revocation_test.go`

### Implementation for User Story 4

- [X] T077 [US4] Implementar a verificação dos domínios de e-mail autorizados (`auth.domain_not_allowed`) em `internal/auth/domains.go`
- [X] T078 [US4] Implementar a criação automática do usuário no primeiro login (perfil `user`, sem áreas) em `internal/users/first_login.go`
- [X] T079 [US4] Implementar a promoção e o rebaixamento de usuários com `user.last_admin` em `internal/api/users_handlers.go` (a listagem de usuários e os endpoints de membros já foram entregues na US1)
- [X] T080 [US4] Implementar a sincronização de membros com a equipe do Gitea (`SyncMembers`) e o reconciliador que revoga acessos em até 5 minutos em `internal/areas/sync.go`
- [X] T081 [US4] Implementar o encerramento das sessões de janela de quem foi removido da área em `internal/workspaces/revoke.go`
- [X] T082 [P] [US4] Criar a tela vazia "Nenhuma área de trabalho" em `web/src/pages/NoAreaPage.ts`
- [X] T083 [P] [US4] Criar a página de áreas e usuários (adicionar a áreas, perfis) em `web/src/pages/AreasUsersPage.ts`

**Checkpoint**: acesso por área e revogação funcionam

---

## Phase 7: User Story 5 - Organizar apps por área e pasta (Priority: P2)

**Goal**: apps agrupados por área e pasta, mover apps, excluir com confirmação e bloquear a exclusão de área com apps.

**Independent Test**: criar apps em duas pastas e vê-los agrupados; mover um app de área; excluir área com apps é bloqueado
(quickstart cenário 14, FR-020, FR-028, FR-028a).

### Tests for User Story 5

- [X] T084 [P] [US5] Test de integração de mover app, excluir área com apps (`area.has_apps`) e excluir app com escolha de manter repositório e publicação em `tests/integration/organize_test.go`

### Implementation for User Story 5

- [X] T085 [US5] Implementar pastas (CRUD) em `internal/areas/folders.go`
- [X] T086 [US5] Implementar mover app entre áreas e pastas com atualização de acesso e do repositório em `internal/apps/move.go`
- [X] T087 [US5] Implementar a exclusão de área bloqueada com a lista de apps (`area.has_apps`) em `internal/areas/delete.go`
- [X] T088 [US5] Implementar a exclusão de app (só admin, confirmação, `keepRepo`, `keepPublication`, remoção do diretório do app (pelo contêiner auxiliar, pois os arquivos pertencem ao uid do workspace) e, se ligado, do contêiner e da rede) em `internal/apps/delete.go`
- [X] T089 [US5] Implementar os endpoints de pastas, mover e excluir em `internal/api/organize_handlers.go`
- [X] T090 [P] [US5] Atualizar a lista de apps com agrupamento por área e pasta e ações de mover e excluir em `web/src/pages/AppsPage.ts`, e incluir o seletor de pasta (opcional) na criação do app em `web/src/pages/CreateAppPage.ts` (FR-021)

**Checkpoint**: organização e ciclo de exclusão completos

---

## Phase 8: User Story 6 - Desligar e retomar o ambiente (TTL), terminal e operação (Priority: P2)

**Goal**: TTL contado após a última janela fechar, limite de inatividade da janela, terminal do container fora do bloqueio,
capacidade e painéis de operação e alertas.

**Independent Test**: fechar todas as janelas, esperar o TTL e ver o ambiente desligar e voltar igual; janela esquecida vira
fechada; terminal do admin não usa o bloqueio (quickstart cenários 8, 10, 11, 12, FR-026 a FR-026h, FR-030a/b).

### Tests for User Story 6

- [X] T091 [P] [US6] Test de integração do TTL (não conta com janela ativa, cancela ao reabrir, desliga após o fim, app publicado permanece, ambiente retoma em até 60 s) em `tests/integration/ttl_windows_test.go` (cobre também a janela esquecida; a retomada em até 60 s roda com Docker em `dockerenv_test.go`)
- [X] T092 [P] [US6] Test de integração da janela esquecida (limite de inatividade vira fechada, libera o bloqueio após a carência e inicia o TTL) em `tests/integration/ttl_windows_test.go`

### Implementation for User Story 6

- [X] T093 [US6] Implementar a tarefa do agendador que aplica carência, inatividade da janela e TTL e, ao fim do TTL, remove o contêiner e a rede do app em `internal/scheduler/ttl_job.go`
- [X] T094 [US6] Implementar a pausa e retomada manual pelo admin em `internal/workspaces/service.go` (`Resume`/`Stop`) e `internal/api/workspace_handlers.go`
- [X] T095 [US6] Implementar o terminal por `docker exec` com TTY em WebSocket, restrito ao admin ou a membros quando `terminal_enabled`, sem usar o bloqueio, em `internal/terminal/terminal.go`
- [X] T096 [US6] Implementar `PATCH /apps/{id}` com `terminalEnabled` e aplicar no `GET/PUT /settings` os campos de TTL, inatividade da janela, carência e máximo de ambientes ligados em `internal/api/settings_handlers.go`
- [X] T097 [US6] Implementar a coleta de métricas a cada 30 s (estatísticas do Docker e `/proc`), resolução de 1 minuto e retenção de 7 dias em `internal/metrics/collector.go`
- [X] T098 [US6] Implementar `GET /operations` e `GET /operations/history` (estado, quem usa, ligados sobre o máximo, início do TTL, memória/CPU/disco) em `internal/api/operations_handlers.go`
- [X] T099 [US6] Implementar `GET /alerts` e `POST /alerts/{id}/read` com o contador de não lidos em `internal/api/alerts_handlers.go`
- [X] T100 [US6] Implementar a sonda horária da chave de IA (chamada barata ao endpoint) que gera o alerta `ai_key_invalid` em `internal/scheduler/ai_key_probe.go`
- [X] T101 [P] [US6] Criar a página do terminal com xterm.js em `web/src/pages/TerminalPage.ts`
- [X] T102 [P] [US6] Criar o painel de operação em `web/src/pages/OperationsPage.ts`
- [X] T103 [P] [US6] Criar o painel de alertas com o contador na barra do admin em `web/src/pages/AlertsPage.ts`

**Checkpoint**: ciclo de vida econômico e operação visível

---

## Phase 9: User Story 7 - Interface simples, em português, com a marca da empresa (Priority: P2)

**Goal**: telas distintas para admin e user, marca configurável, i18n nativo, Material Design escuro e WCAG 2.1 AA.

**Independent Test**: alterar marca e ver a tela do user refletir em menos de 1 minuto; rodar axe nas telas sem violações AA
(quickstart cenário 16, FR-023, FR-024, FR-024a/b/c, SC-008, SC-012).

### Tests for User Story 7

- [X] T104 [P] [US7] Test e2e com Playwright e axe-core de todas as telas (WCAG 2.1 AA) em `tests/e2e/accessibility.spec.ts` (escrito; não executado sem navegador; rotas `/admin/audit` e `/admin/security` dependem de T119/T125)
- [X] T105 [P] [US7] Test que falha se houver texto de interface fora do catálogo i18n em `tests/e2e/i18n_lint.spec.ts` (a análise estática também roda em `web/tests/i18n-lint.test.ts`)
- [X] T106 [P] [US7] Test e2e de que a mudança de marca aparece na tela do user em menos de 1 minuto (SC-012) em `tests/e2e/branding.spec.ts` (escrito com `page.clock`; não executado sem navegador)

### Implementation for User Story 7

- [X] T107 [US7] Implementar o serviço de marca (nome, logotipo, cores, textos por organização) e `GET/PUT /branding`, `PUT /branding/logo` em `internal/branding/branding.go`
- [X] T108 [US7] Implementar a tela de customização de marca do admin em `web/src/pages/BrandingPage.ts`
- [X] T109 [US7] Implementar o cabeçalho do admin com nome e logotipo do Averitor (espaço reservado) e da empresa em `web/src/components/AdminShell.ts`
- [X] T110 [US7] Implementar o cabeçalho simples do user apenas com o logotipo da empresa em `web/src/components/UserShell.ts`
- [X] T111 [US7] Aplicar as cores da marca ao tema escuro Material sem quebrar o contraste AA em `web/src/theme/brand.ts`
- [X] T112 [US7] Revisar o catálogo `pt-BR` para linguagem não técnica e o próximo passo possível em `web/src/i18n/pt-BR.json` (FR-025)
- [X] T113 [US7] Implementar navegação por teclado e rótulos para leitores de tela nos componentes em `web/src/components/`

**Checkpoint**: interface final por perfil e acessível

---

## Phase 10: User Story 9 - Detecção básica de segredos expostos (Priority: P2)

**Goal**: varredura dos repositórios por push e diária, com resumo por app e alertas de gravidade alta ao admin.

**Independent Test**: commitar um segredo de teste e ver o alerta em minutos e sempre em até 24 h (quickstart cenário 13, SC-010).

### Tests for User Story 9

- [X] T114 [P] [US9] Test de integração da varredura (segredo detectado gera alerta de gravidade alta; app limpo aparece "Sem alertas" com data) em `tests/integration/scan_test.go`

### Implementation for User Story 9

- [X] T115 [US9] Implementar a fila de um repositório por vez com teto de memória e a detecção de segredos (regras do gitleaks executadas em um subcomando de vida curta `averitor scan`, com teto de memória, sobre o conteúdo obtido por `FetchSnapshot` em diretório temporário sob `/data/tmp/scan` que é apagado ao fim) em `internal/scan/scanner.go` e `cmd/averitor/main.go` (subcomando `scan`)
- [X] T116 [US9] Implementar o disparo por webhook de push e a varredura diária completa, ambos chamando `averitor scan` como subprocesso, em `internal/scan/schedule.go`
- [X] T117 [US9] Implementar o resumo por app e a criação de alertas `secret_exposed` (sem o valor do segredo) em `internal/scan/results.go`
- [X] T118 [US9] Implementar `GET /security` em `internal/api/security_handlers.go`
- [X] T119 [P] [US9] Criar a página de segurança do admin em `web/src/pages/SecurityPage.ts`

**Checkpoint**: detecção básica de segredos funcionando

---

## Phase 11: User Story 8 - Usar GitHub como repositório (Priority: P3)

**Goal**: o GitHub como segunda origem de repositório, sem espelhar áreas, com credencial da organização.

**Independent Test**: uma Receita com origem GitHub e destino Coolify cria o repositório no GitHub e publica; conexão inválida
é detectada no teste de conexão (quickstart, FR-005, SC-007).

### Tests for User Story 8

- [X] T120 [P] [US8] Test de contrato do adaptador GitHub contra servidor falso (cria, repete, falha e retoma, credencial inválida) em `tests/contract/github_test.go`

### Implementation for User Story 8

- [X] T121 [US8] Implementar o adaptador GitHub (`MirrorsAreas=false`, `EnsureRepo`, `SeedFiles`, `EnsureDeployKey` de leitura e de escrita, `EnsureWebhook`, `FetchSnapshot`, `DeleteRepo`) em `internal/providers/repo/github/github.go`
- [X] T122 [US8] Registrar o GitHub no registro de provedores e ajustar as etapas para pular o espelhamento de áreas quando `MirrorsAreas=false` em `cmd/averitor/main.go` e `internal/provisioning/steps.go` (capacidades `MirrorsAreas` e `WebhookAuthHeader`; no GitHub o gatilho de deploy depende do próprio destino)
- [X] T123 [US8] Adicionar o GitHub ao formulário de conexões com teste de conexão e mensagens claras em `web/src/pages/ConnectionsPage.ts`

**Checkpoint**: GitHub e Gitea intercambiáveis por Receita

---

## Phase 12: Polish & Cross-Cutting Concerns

**Purpose**: melhorias que atravessam várias histórias

- [X] T124 Implementar a consulta de auditoria `GET /audit` e a limpeza diária com retenção padrão de 12 meses configurável em `internal/audit/query.go` e `internal/scheduler/retention_job.go` (FR-029, FR-029a)
- [X] T125 [P] Criar a página de auditoria em `web/src/pages/AuditPage.ts`
- [X] T126 [P] Implementar a validação dos domínios de e-mail e do sufixo de domínio nas configurações com mensagens em `internal/settings/validate.go`
- [X] T127 Test do orçamento de memória em `tests/memory/rss_test.go` (semear 200 usuários e 500 apps e medir o RSS sem ambientes; deve ficar abaixo de 512 MB, também com a varredura ativa) e registrar o resultado, com o impacto de cada dependência nova, a cada entrega em `docs/release-checklist.md`
- [X] T128 Endurecimento de segurança: nenhum segredo em respostas ou logs, cabeçalhos de segurança, validação de entradas de webhooks e sessões em `internal/api/security_middleware.go`
- [X] T129 [P] Documentar a instalação, o `docker-socket-proxy`, as variáveis, o local único dos dados para backup (`/data`: banco e `workspaces/`), a quota de disco opcional do sistema de arquivos (fora do Averitor), o `AVERITOR_DATA_HOST_PATH` e o `AVERITOR_WORKSPACE_UID`, a configuração `default-address-pools` do Docker para as redes por ambiente (no máximo 20 ao mesmo tempo) e a atualização da imagem do workspace em `deploy/README.md`
- [X] T130 [P] Documentar como adicionar um novo provedor (contratos e testes) em `docs/providers.md`
- [X] T131 Reconciliação no reinício do servidor (estado dos ambientes por rótulos e retomada dos processos de provisionamento pendentes) em `internal/runtime/docker/reconcile.go`
- [X] T132 Instrumentar `audit.Record` nos serviços (criar/mover/excluir app, trocar Receita, pausar/retomar, takeover e liberação de bloqueio, mudança de acesso e de papel) em `internal/apps/`, `internal/workspaces/`, `internal/areas/`, `internal/users/` (FR-029)
- [X] T133 [P] Script e teste de desacoplamento: com o Averitor parado, os apps publicados continuam respondendo (SC-013, FR-027, FR-034b/c) em `tests/integration/decoupling_test.go`
- [X] T134 [P] Test de que login, editor com WebSocket e terminal funcionam atrás de um proxy reverso somente TCP (FR-033) em `tests/integration/tcp_only_test.go`
- [X] T135 Executar e ajustar os 19 cenários do quickstart em `specs/001-workspace-governance-platform/quickstart.md`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: sem dependências.
- **Foundational (Phase 2)**: depende do Setup; BLOQUEIA todas as histórias.
- **User Stories (Phase 3+)**: dependem da Fase 2.
- **Polish (Final)**: depende das histórias desejadas.

### User Story Dependencies

- **US3 (Receitas, P1)**: depende só da Fase 2.
- **US1 (Criar app, P1)**: depende da Fase 2 e usa Receitas e conexões da US3.
- **US2 (Trabalhar com IA, P1)**: depende de US1 (app e ambiente criados) e da imagem do workspace.
- **US4 (Login e acesso, P2)**: depende da Fase 2; a sincronização de equipe usa o adaptador Gitea da US1.
- **US5 (Organizar, P2)**: depende de US1.
- **US6 (TTL e operação, P2)**: depende de US2 (janelas e bloqueio).
- **US7 (Interface e marca, P2)**: depende das páginas das histórias anteriores para a revisão de acessibilidade.
- **US9 (Segredos, P2)**: depende de US1 (webhooks e alertas) e da Fase 2.
- **US8 (GitHub, P3)**: depende de US1 (interfaces de provedor).

### Within Each User Story

- Tests obrigatórios da constituição primeiro e devem falhar antes da implementação.
- Interfaces e modelos antes de serviços; serviços antes de endpoints; endpoints antes da UI.

### Parallel Opportunities

- Setup: T003 a T006 em paralelo.
- Foundational: T012 a T015, T020 a T023, T027 a T030 em paralelo.
- US3: T031 e as páginas T038 e T039 em paralelo com serviços diferentes.
- US1: T040 a T043 em paralelo; T045 e T046 em paralelo; T054 e T055 em paralelo.
- US2: T057 a T060; T061 a T063; T072 e T073 em paralelo.
- US6 e US9 podem andar em paralelo depois da US2 e da US1.

---

## Parallel Example: User Story 1

```bash
# Tests obrigatórios da constituição, juntos:
Task: "Test de contrato do adaptador Gitea em tests/contract/gitea_test.go"
Task: "Test de contrato do adaptador Coolify em tests/contract/coolify_test.go"
Task: "Test de integração do motor de provisionamento em tests/integration/provisioning_test.go"

# Adaptadores, juntos:
Task: "Implementar o adaptador Gitea em internal/providers/repo/gitea/gitea.go"
Task: "Implementar o adaptador Coolify em internal/providers/publisher/coolify/coolify.go"
```

---

## Implementation Strategy

### MVP First (US3 + US1 + US2)

1. Fase 1 (Setup) e Fase 2 (Foundational).
2. Fase 3 (US3), Fase 4 (US1) e Fase 5 (US2).
3. **PARAR e VALIDAR**: quickstart cenários 1 a 9.
4. Publicar/demonstrar o fluxo Receita → app → editor → publicação.

### Incremental Delivery

1. Fundação pronta.
2. MVP (US3, US1, US2) → validar → demonstrar.
3. US4 (acesso) e US5 (organizar) → validar.
4. US6 (TTL, terminal, operação) → validar o consumo de memória e o ciclo de vida.
5. US7 (marca e acessibilidade) e US9 (segredos) → validar.
6. US8 (GitHub) e Polish.

### Parallel Team Strategy

Com mais de uma pessoa: após a Fase 2, uma pessoa em US3 e US1 (provedores e motor), outra na imagem do workspace e no proxy
(início da US2), outra no frontend (esqueleto, temas e páginas).

---

## Notes

- [P] = arquivos diferentes, sem dependência.
- O rótulo [Story] liga a tarefa à história da spec para rastreabilidade.
- Cada história deve poder ser concluída e testada de forma independente.
- Verificar que os testes falham antes de implementar.
- Fazer commit após cada tarefa ou grupo lógico.
