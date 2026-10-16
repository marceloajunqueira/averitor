---

description: "Lista de tarefas do Averitor: Gestão da publicação pelo portal"
---

# Tasks: Gestão da publicação pelo portal do Averitor

**Input**: documentos de design em `/specs/002-publishing-management/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição (Fluxo de Desenvolvimento e Qualidade) exige teste de contrato para cada
adaptador de provedor, integração para as etapas de provisionamento, medição do orçamento de memória e verificação de
acessibilidade, e o plano lista as propriedades de segurança do gateway como testes obrigatórios. Por isso este arquivo inclui
só esses testes, marcados como "Test". Demais testes de unidade são opcionais.

**Organization**: tarefas agrupadas por user story. As três histórias P1 (US1, US2, US3) formam o MVP; as três P2 (US4, US5, US6)
vêm depois. Numeração das histórias: US1 Variáveis e segredos; US2 Progresso e logs; US3 Auditoria de envios; US4 Acesso ao app;
US5 Liberação para a área; US6 Republicar, reiniciar e voltar versão (a história de domínios foi removida da spec).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US6 conforme spec.md
- Caminhos exatos nas descrições; restrições do data-model.md citadas literalmente

## Path Conventions

Aplicação web em um único repositório (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `tests/`, `scripts/`.

---

## Phase 1: Setup e portões (Gates)

**Purpose**: decisões e preparação que bloqueiam o restante

**⚠️ CRITICAL**: T001 a T003 são portões; nenhuma tarefa de código começa antes de T001 e T003

- [X] T001 Gate: aprovar e aplicar as emendas E1 (Princípio II), E2 (Princípio IV) e E3 (Princípio V) de `specs/002-publishing-management/plan.md` (seção "Emendas propostas") em `.specify/memory/constitution.md`, subindo a versão de 1.0.0 para 1.1.0 e atualizando o Sync Impact Report (usar `/speckit-constitution`)
- [X] T002 Gate: decidir e registrar em `specs/002-publishing-management/spec.md` (FR-017, Assumptions e Clarifications) o ajuste de `research.md` D11: em pushes do editor, o provedor só enxerga a identidade técnica do Averitor, então a autoria passa a ser do detentor do bloqueio no instante do envio, conferida com o e-mail do commit
- [X] T003 Gate: validar V1 a V8 de `specs/002-publishing-management/research.md` contra o Coolify em uso (instância de teste) e registrar, no fim do mesmo arquivo, o resultado de cada uma e a alternativa adotada (envs em lote, reinício, logs do app, rollback/commit fixo, rótulos, marcadores do log, `pusher` por chave de implantação e HTTP entre gateway e Traefik)
- [X] T004 Promover `gopkg.in/yaml.v3` a dependência direta em `go.mod` e `go.sum` (`go mod tidy`)
- [X] T005 [P] Criar os pacotes novos com `doc.go` e comentário de propósito: `internal/publications/`, `internal/appenv/`, `internal/pushes/`, `internal/appaccess/`, `internal/gateway/`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: base compartilhada que DEVE existir antes de qualquer user story

**⚠️ CRITICAL**: nenhuma user story começa antes desta fase terminar

- [X] T006 Criar a migração `internal/db/migrations/0011_publication_mgmt.sql` conforme `data-model.md`: em `apps` as colunas `publication_mgmt_enabled INTEGER NOT NULL DEFAULT 0`, `visibility TEXT NOT NULL CHECK IN ('protected','public','unmanaged')` e `pinned_commit TEXT NOT NULL DEFAULT ''`, com `UPDATE apps SET visibility = 'unmanaged'` para os existentes (o código de criação de app define `protected`, não o DEFAULT); tabelas `app_env_vars` (`name` com regra `^[A-Za-z_][A-Za-z0-9_]{0,127}$` e único por app; `source` CHECK IN ('declared','manual'); `state` CHECK IN ('declared','set','unused'); `value_sealed BLOB NULL`; `value_hash` e `applied_hash TEXT NOT NULL DEFAULT ''`), `app_access_grants` (PK (`app_id`, `email`), e-mail em minúsculas), `publications` (`source` CHECK IN ('push','manual','env_apply','rollback','unpin','retry'); `state` CHECK IN ('queued','running','success','failed','cancelled'); `stage` CHECK IN ('queued','fetching','building','starting','verifying','live','failed'); `stage_log TEXT NOT NULL DEFAULT '[]'`; índice (`app_id`, `started_at` DESC); índice parcial único em `app_id` onde `state IN ('queued','running')`; índice parcial único em `app_id` onde `active = 1`) e `repo_pushes` (único por (`app_id`, `delivery_id`); `origin` CHECK IN ('editor','external')); toda tabela com `org_id`
- [X] T007 [P] Estender `internal/settings/settings.go` com `appLoginConnectionId` (padrão `""`), `appSessionHours` (padrão 8, faixa 1 a 72), `revocationMinutes` (padrão 5, faixa 1 a 15), `publicationLogRetentionDays` (padrão 30, faixa 7 a 180), `publicationLogMaxKB` (padrão 256, faixa 64 a 1024) e `publicationsPerApp` (padrão 50, faixa 10 a 200) em `Settings`, `Defaults()` e `normalize` (erros por `FieldError`), com testes em `internal/settings/settings_test.go`
- [X] T008 [P] Estender `internal/apps/repo.go` (`App`, leitura e `Create`) com `PublicationMgmtEnabled`, `Visibility` (`protected`, `public` ou `unmanaged`) e `PinnedCommit`, e adicionar `SetPublicationMgmtEnabled`, `SetVisibility` e `SetPinnedCommit` no molde de `SetTerminalEnabled`; a criação de app grava `visibility = 'protected'`; atualizar `internal/apps/repo_test.go`
- [X] T009 [P] Acrescentar os códigos de erro (`publication.in_progress`, `publication.pinned`, `publication.not_rollbackable`, `publication.capability_missing`, `env.invalid_name`, `env.exists`, `env.declared_in_use`, `access.public_requires_confirm`, `access.email_invalid`, `access.domain_not_allowed`, `settings.app_login_invalid`, `app.login_not_configured`) com seus status HTTP em `internal/api/apierr/apierr.go` e o texto pt-BR de cada um em `web/src/i18n/pt-BR.json`
- [X] T010 [P] Acrescentar os tipos de alerta `env_missing` (média), `drift` (baixa) e `app_login_unavailable` (alta) em `internal/alerts/alerts.go`, com as chaves `alert.env_missing`, `alert.drift` e `alert.app_login_unavailable` (e `Params.stage` em `alert.publication_failed`) em `web/src/i18n/pt-BR.json`
- [X] T011 Ampliar os contratos em `internal/providers/types.go` conforme `contracts/provider-adapters.md`: `PublisherCapabilities`, `EnvVar`, `Deployment`, os métodos novos de `Publisher` (`Capabilities`, `ListEnv`, `SyncEnv`, `Restart`, `ListDeployments`, `DeploymentLog`, `AppLog`, `PinCommit`) e `RepoProvider.ReadFile`; manter o projeto compilando com implementações que devolvem `*providers.Error` com `CodeNotFound` e capacidades `false` em `internal/providers/publisher/coolify/coolify.go`, `internal/providers/repo/gitea/gitea.go` e `internal/providers/repo/github/github.go`, e atualizar os dublês de teste em `tests/contract/` e `tests/integration/`
- [X] T012 Implementar o repositório de publicações em `internal/publications/repo.go` (criar, atualizar etapa e `stage_log`, finalizar, marcar `active` com no máximo uma por app, substituir publicação queued/running por `cancelled`, listar por app e retenção que preserva a ativa e a última com falha) com testes em `internal/publications/repo_test.go`, incluindo o índice parcial que impede publicações simultâneas (FR-036)
- [X] T013 [P] Implementar a máscara de segredos de logs em `internal/publications/mask.go`: substitui por `***` os valores de segredos conhecidos do app (correspondência exata, mínimo 4 caracteres) e aplica as regras do gitleaks já usadas em `internal/scan/`; teste em `internal/publications/mask_test.go` (FR-013, SC-006)
- [X] T014 Implementar o guard `RequirePublicationManager` (admin, ou membro da área do app com `publication_mgmt_enabled`) e o esqueleto `PublicationAPI` com `Mount` em `internal/api/publication_handlers.go`, registrando-o em `cmd/averitor/main.go` na lista `Mounts`; respostas `forbidden` valem também para chamadas diretas (FR-034)
- [X] T015 [P] Test: guard da gestão — admin passa, membro sem liberação e pessoa fora da área recebem `forbidden`, membro com liberação passa, remoção da área tem efeito imediato (FR-034, FR-035) em `tests/integration/publication_guard_test.go`

**Checkpoint**: base pronta; as histórias podem começar (US4 pode correr em paralelo às demais)

---

## Phase 3: User Story 1 - Gerenciar variáveis de ambiente e segredos pelo portal (Priority: P1) 🎯 MVP

**Goal**: o admin vê as variáveis declaradas no repositório, preenche, aplica e o app passa a usar os valores, sem abrir o Coolify.

**Independent Test**: um app declara `${API_URL}` e `${API_TOKEN:?...}`; o admin preenche as duas pelo portal, aplica e o app em execução recebe os valores; o segredo fica mascarado e a auditoria registra só os nomes (quickstart, cenário 1).

### Tests for User Story 1 (obrigatórios por adaptador e serviço)

- [X] T016 [P] [US1] Test: leitor de `compose.yaml` — `${NOME}`, `${NOME:-padrão}`, `${NOME:?mensagem}` (obrigatória), itens de `environment` sem valor, comentários e blocos multilinha em `internal/appenv/compose_test.go`
- [X] T017 [P] [US1] Test de contrato do Coolify para `ListEnv`, `SyncEnv` (cria, atualiza, remove; repete sem duplicar; 5xx uma vez e retoma; credencial inválida; destino fora do ar) e `Restart` com o fallback de `Deploy` em `tests/contract/coolify_test.go`
- [X] T018 [P] [US1] Test de contrato de `ReadFile` do GitHub e do Gitea (arquivo existente, ausente → `provider.not_found`, acima de 1 MB recusado) em `tests/contract/github_test.go` e `tests/contract/gitea_test.go`
- [X] T019 [P] [US1] Test de integração: detecção das declaradas, preenchimento, aplicar (envia ao destino e reinicia), variável obrigatória sem valor, máscara de segredo na API e na auditoria em `tests/integration/publication_env_test.go` (FR-005 a FR-009, SC-006)

### Implementation for User Story 1

- [X] T020 [P] [US1] Implementar `ReadFile` (limite de 1 MB; `provider.not_found` quando não existe) nos adaptadores em `internal/providers/repo/github/github.go` e `internal/providers/repo/gitea/gitea.go`
- [X] T021 [US1] Implementar `Capabilities` (`Envs`, `Restart`), `ListEnv`, `SyncEnv` (lote conforme V1, com fallback para chamadas individuais; envia como variável de execução e de construção; idempotente) e `Restart` (endpoint de reinício conforme V2, com fallback para `Deploy`) em `internal/providers/publisher/coolify/coolify.go`
- [X] T022 [P] [US1] Implementar o leitor de `compose.yaml` com `gopkg.in/yaml.v3` e a inferência de segredo por nome (`KEY`, `SECRET`, `TOKEN`, `PASSWORD`, `PASS`, `PRIVATE`) em `internal/appenv/compose.go`
- [X] T023 [US1] Implementar o repositório de variáveis em `internal/appenv/repo.go` sobre `app_env_vars`: valor selado com `secrets.Sealer` (nunca devolvido se `is_secret`), `name` validado por `^[A-Za-z_][A-Za-z0-9_]{0,127}$`, valor de até 8 KB, `state` em `declared`/`set`/`unused` e as transições de `data-model.md`, `value_hash` e `applied_hash`, exclusão negada para `declared` ainda referenciada (`env.declared_in_use`)
- [X] T024 [US1] Implementar o serviço em `internal/appenv/service.go`: `Detect` (lê o `compose.yaml` do ramo publicado por `RepoProvider.ReadFile` e atualiza as declaradas), `List`, `Set`, `Create`, `Delete`, `Apply` (calcula o delta pendente, chama `SyncEnv` e `Restart`, cria a publicação de origem `env_apply` em `internal/publications/repo.go` e grava `applied_hash`), `MissingRequired` (FR-008) e o alerta `env_missing` para variáveis novas sem valor
- [X] T025 [US1] Implementar a deriva e a importação em `internal/appenv/drift.go`: compara nomes e hashes das variáveis do Averitor com `ListEnv` (FR-003) e importa, selando, as variáveis atuais do Coolify na primeira abertura de apps `unmanaged` (D14); gera o alerta `drift`
- [X] T026 [US1] Chamar `Detect` ao fim da etapa `primeira_publicacao` e gravar `visibility = 'protected'` na criação do app em `internal/provisioning/steps.go`, com o teste em `tests/integration/provisioning_test.go`
- [X] T027 [US1] Ligar `Detect` ao `OnPush` já existente (detecta variáveis novas a cada push no ramo publicado) na composição de `cmd/averitor/main.go`
- [X] T028 [US1] Implementar as rotas `GET/POST /apps/{id}/publication/env`, `PUT/DELETE /apps/{id}/publication/env/{name}`, `POST /apps/{id}/publication/env/apply` e `GET /apps/{id}/publication/drift` em `internal/api/publication_handlers.go`, com `Cache-Control: no-store` e auditoria `env.set`, `env.delete` e `env.apply` (só nomes, nunca valores) via `internal/audit/audit.go`
- [X] T029 [P] [US1] Acrescentar os tipos e métodos de variáveis em `web/src/api/types.ts` e `web/src/api/client.ts`
- [X] T030 [US1] Criar `web/src/components/PublicationPanel.ts` com a aba "Variáveis" (estado sem valor/preenchida/não usada/pendente, valor mascarado dos segredos, adicionar, excluir com confirmação, botão "Aplicar" e aviso de mudanças pendentes) e integrá-la ao detalhe do app em `web/src/pages/AppsPage.ts`
- [X] T031 [P] [US1] Acrescentar os textos da aba em `web/src/i18n/pt-BR.json` (sem texto fixo no código)
- [X] T032 [P] [US1] Test: aba de variáveis e acessibilidade WCAG 2.1 AA (axe-core) em `tests/e2e/publication_panel.spec.ts`

**Checkpoint**: US1 funcional e testável sozinha (valida o cenário 1 do quickstart)

---

## Phase 4: User Story 2 - Acompanhar a publicação e ver o erro quando falha (Priority: P1)

**Goal**: o portal mostra o progresso por etapas e, na falha, a etapa e o registro completo da build, sem o Coolify.

**Independent Test**: um push com erro de construção mostra "construindo → falhou", abre o log com o erro e mantém a versão anterior; o push corrigido chega a "no ar"; o valor de um segredo aparece como `***` no log (quickstart, cenário 2).

### Tests for User Story 2

- [X] T033 [P] [US2] Test de contrato do Coolify para `ListDeployments`, `DeploymentLog` (offset, `next`, `done`), `AppLog`, mapa de estados e etapas por marcadores do log com fallback `building` em `tests/contract/coolify_test.go`
- [X] T034 [P] [US2] Test de integração do acompanhamento: etapas e horários em `stage_log`, `failed_stage`, trecho final do log limitado a `publicationLogMaxKB`, alerta `publication_failed` com a etapa, versão anterior permanece `active` na falha em `tests/integration/publication_tracker_test.go` (FR-010, FR-011, FR-014, FR-015)

### Implementation for User Story 2

- [X] T035 [US2] Implementar `ListDeployments`, `DeploymentLog`, `AppLog` (conforme V3, com `PublisherCapabilities.AppLogs = false` se não existir) e a derivação das etapas `queued`/`fetching`/`building`/`starting`/`verifying`/`live`/`failed` por marcadores do log (V6) em `internal/providers/publisher/coolify/coolify.go` e `internal/providers/publisher/coolify/stages.go`
- [X] T036 [US2] Implementar `Tracker` em `internal/publications/tracker.go`, substituindo `PublicationTracker` de `internal/apps/publication_status.go`: consulta o destino a cada 5 s enquanto há publicação ativa, grava etapa e `stage_log`, finaliza com resultado, guarda o trecho final mascarado do log (`log_tail`, `log_truncated`), atualiza `apps.last_publication_status`, cria o alerta `publication_failed` com `stage` e audita `publication.finished`; remover o código antigo e ajustar `cmd/averitor/main.go` e `internal/api/hooks_handlers.go`
- [X] T037 [US2] Implementar o serviço em `internal/publications/service.go`: `Summary` (`live`, `publishing`, `failed`, `none`), `List`, `Get`, `Log(offset)` (busca ao vivo no destino com máscara; se o destino já não tem, devolve o trecho guardado com `source: stored`) e `AppLog` (até 500 linhas)
- [X] T038 [US2] Implementar as rotas `GET /apps/{id}/publication`, `GET /apps/{id}/publications`, `GET /apps/{id}/publications/{pid}`, `GET /apps/{id}/publications/{pid}/log` e `GET /apps/{id}/publication/app-log` em `internal/api/publication_handlers.go`, com `Cache-Control: no-store` e `publication.capability_missing` quando o destino não oferece logs de execução
- [X] T039 [US2] Estender o `RetentionJob` em `internal/scheduler/retention_job.go` para apagar publicações acima de `publicationsPerApp` ou mais antigas que `publicationLogRetentionDays`, preservando a ativa e a última com falha, com teste em `internal/scheduler/scheduler_test.go`
- [X] T040 [P] [US2] Acrescentar tipos e métodos de publicação e log em `web/src/api/types.ts` e `web/src/api/client.ts`
- [X] T041 [US2] Estender `web/src/components/PublicationPanel.ts` com as abas "Resumo" (estado, endereço, progresso por etapas com horário, consulta a cada 3 s só enquanto há publicação ativa), "Histórico" (lista e visualizador de log com copiar e aviso de início cortado) e "Logs do app"
- [X] T042 [P] [US2] Acrescentar os textos de etapas, estados e logs em `web/src/i18n/pt-BR.json` e a etapa na mensagem do alerta em `web/src/pages/AlertsPage.ts`
- [X] T043 [P] [US2] Test: progresso, falha com log e acessibilidade em `tests/e2e/publication_panel.spec.ts`

**Checkpoint**: US1 e US2 funcionam juntas (cenários 1 e 2 do quickstart)

---

## Phase 5: User Story 3 - Auditar os envios ao repositório e as publicações (Priority: P1)

**Goal**: cada push e cada publicação resultante ficam na auditoria, com quem enviou, o que foi enviado e o resultado, inclusive envios feitos fora do editor.

**Independent Test**: dois pushes (um pelo editor, outro direto no GitHub/Gitea) aparecem na auditoria com autor, ramo, SHA e mensagem; o direto aparece como "fora do ambiente de edição"; duplicata e ramo não publicado não disparam nada (quickstart, cenário 3).

### Tests for User Story 3

- [X] T044 [P] [US3] Test: leitura dos payloads de push do GitHub e do Gitea (ref, `pusher`, commits, autor, `forced`, cabeçalhos de entrega) com amostras reais em `internal/pushes/payload_test.go`
- [X] T045 [P] [US3] Test de integração: duplicata descartada por `delivery_id`, ramo não publicado registrado sem publicar, origem `editor` x `external`, nome do usuário pelo e-mail ou "fora do Averitor", vínculo com a publicação em `tests/integration/pushes_audit_test.go` (FR-017 a FR-021, SC-005)

### Implementation for User Story 3

- [X] T046 [P] [US3] Implementar a leitura dos payloads de push (GitHub e Gitea) em `internal/pushes/payload.go`
- [X] T047 [US3] Implementar `Service.Record` em `internal/pushes/service.go` e o repositório em `internal/pushes/repo.go` sobre `repo_pushes`: `delivery_id` único por (`app_id`, `delivery_id`), `head_message` só com a primeira linha e até 200 caracteres (sem conteúdo do código), `pusher_user_id` pelo e-mail do usuário, `origin` (`editor` ou `external`) conforme `research.md` D11 e a auditoria `repo.push` com os campos de `data-model.md`
- [X] T048 [P] [US3] Implementar o relato da identidade técnica do Averitor (`IdentityReporter` opcional nos adaptadores) em `internal/providers/repo/gitea/gitea.go` e `internal/providers/repo/github/github.go` e gravá-la como `config.botLogin` da conexão ao testar, em `internal/connections/service.go`
- [X] T049 [P] [US3] Implementar `HolderAt(ctx, appID, t)` (detentor do bloqueio no instante, considerando `acquired_at`, `released_at` e `grace_until`) em `internal/workspaces/lock.go`, com teste em `tests/integration/lock_test.go`
- [X] T050 [US3] Reescrever o tratamento do push em `internal/api/hooks_handlers.go`: validar assinatura, descartar entrega duplicada, registrar o push, e só disparar publicação (GitHub: `Deploy`; Gitea: gatilho do Coolify) quando o ramo é o publicado e `apps.pinned_commit` está vazio, criando a linha em `publications` (`source = 'push'`) e iniciando o `Tracker`; manter a fila da varredura de segredos
- [X] T051 [US3] Estender `internal/audit/query.go` e `internal/api/audit_handlers.go` para devolver os campos de `repo.push` e `publication.finished` e permitir o filtro por app, e acrescentar o vínculo "ver publicação" nos detalhes
- [X] T052 [US3] Exibir `repo.push` e `publication.finished` (mensagem, ramo, SHA curto, selo "fora do ambiente de edição" e "fora do Averitor", link para a publicação) em `web/src/pages/AuditPage.ts` e `web/src/i18n/pt-BR.json`
- [X] T053 [US3] Estender a retenção de `repo_pushes` à mesma regra de `auditRetentionMonths` em `internal/scheduler/retention_job.go`
- [X] T054 [P] [US3] Test: filtro de auditoria por app e por `repo.push`, exibição dos selos e acessibilidade em `tests/e2e/admin_pages.spec.ts`

**Checkpoint**: P1 completo (US1, US2, US3): MVP

---

## Phase 6: User Story 4 - Definir quem acessa o app publicado (Priority: P2)

**Goal**: apps protegidos por login no provedor de login dos apps (Google, Microsoft 365 ou outro OIDC), com lista de acesso gerida no Averitor e app público opcional, sem Averitor no caminho de dados.

**Independent Test**: sem sessão, o app leva ao login e volta; fora da área, acesso negado; concessão e retirada têm efeito dentro do prazo de revogação; o app continua acessível com o Averitor parado para quem tem sessão (quickstart, cenários 4, 5 e 8).

### Tests for User Story 4

- [X] T055 [P] [US4] Test de contrato do gateway com as propriedades de `contracts/gateway.md`: cabeçalhos `X-Averitor-User-*` e `X-Forwarded-User` descartados, ticket de outro host, expirado, adulterado ou reutilizado recusado, `rd` externo ou com `//` recusado, cookie de um host não vale em outro, remoção do e-mail do snapshot nega na próxima requisição, snapshot em cache mantém quem tem cookie com o Averitor parado, reinício restaura o snapshot do arquivo em `tests/contract/gateway_test.go`
- [X] T056 [P] [US4] Test de integração: handshake `/apps-auth/start` e `/apps-auth/callback` (e-mail verificado, domínio autorizado, autorização por admin, membro e concessão), tela de acesso negado, `public` exige `confirm`, revogação em até `revocationMinutes` em `tests/integration/appaccess_test.go`
- [X] T057 [P] [US4] Test: construção e ETag do snapshot (admins, membros, concessões; `unmanaged` fora das rotas) em `internal/appaccess/snapshot_test.go`

### Implementation for User Story 4

- [X] T058 [P] [US4] Ler `AVERITOR_GATEWAY_TOKEN` e `AVERITOR_GATEWAY_KEY` (mínimo de 32 bytes) em `internal/config/config.go`; sem eles, as rotas internas e o fluxo `/apps-auth/*` ficam desligados e a visibilidade `protected` mostra "login dos apps indisponível"
- [X] T059 [P] [US4] Expor `EmailVerified` na identidade retornada por `internal/auth/oidc.go` e recusar o provedor `github` como login dos apps em `internal/auth/logins.go`
- [X] T060 [P] [US4] Implementar o repositório de concessões em `internal/appaccess/repo.go` sobre `app_access_grants` (e-mail em minúsculas, formato validado, domínio dentro dos `allowedEmailDomains` da conexão de login dos apps)
- [X] T061 [US4] Implementar o serviço em `internal/appaccess/service.go`: `Authorize(host, email)` (admin, membro da área ou concessão), troca de visibilidade (`public` só com `confirm`; `unmanaged` não aceito como destino) e a auditoria `app.visibility`, `app.access.grant` e `app.access.revoke`
- [X] T062 [US4] Implementar o snapshot em `internal/appaccess/snapshot.go` (rotas por host com `appId`, `visibility`, `upstream` vindo de `config.gatewayUpstream` e `emails`; `ETag`; notificação de mudança para a espera longa de até 30 s)
- [X] T063 [US4] Implementar ticket e estado em `internal/appaccess/sso.go`: JWS HS256 com `go-jose` (campos `aud`, `sub`, `name`, `exp` de 60 s e `jti`), subchaves HKDF `"averitor/gateway/ticket"` e `"averitor/gateway/cookie"`, `state` assinado, `rd` apenas relativo e sem `//`
- [X] T064 [US4] Implementar as rotas `GET /apps-auth/start` e `GET /apps-auth/callback` (instância própria de `auth.ConnLogins` com retorno `{PublicURL}/apps-auth/callback`, nonce em cookie de 10 min com `SameSite=Lax`) e as rotas de admin `GET/PUT /apps/{id}/publication/access` e `PUT/DELETE /apps/{id}/publication/access/grants` em `internal/api/appaccess_handlers.go`, mais as rotas internas `GET /internal/gateway/snapshot` e `POST /internal/gateway/heartbeat` (bearer) em `internal/api/gateway_internal_handlers.go`; registrá-las em `cmd/averitor/main.go`
- [X] T065 [US4] Validar `appLoginConnectionId` (conexão `identity` de provedor `oidc`; erro `settings.app_login_invalid`) ao salvar `GET/PUT /settings`, em `internal/settings/settings.go` e no handler de configurações em `internal/api/operations_handlers.go`
- [X] T066 [P] [US4] Acrescentar `config.gatewayUpstream` à normalização da conexão do destino de publicação em `internal/connections/service.go` e o campo no formulário do Coolify em `web/src/pages/IntegrationsPage.ts`
- [X] T067 [US4] Implementar o gateway em `internal/gateway/server.go`: resolução do host, visibilidades `public` e `protected`, `httputil.ReverseProxy` com `Transport` compartilhado, WebSocket, remoção dos cabeçalhos de identidade recebidos e injeção de `X-Averitor-User-Email`, `X-Averitor-User-Name` e `X-Averitor-Gateway`, `302` para o login em `GET`/`HEAD` e `401` com `loginUrl` nas demais ou quando pede JSON, `403` com página de acesso negado
- [X] T068 [P] [US4] Implementar o cookie `__Host-averitor_app` (host-only, `HttpOnly`, `Secure`, `SameSite=Lax`, sem `Domain`, `exp = iat + sessionHours`) e a validação do ticket com cache de `jti` de uso único por 2 min em `internal/gateway/cookie.go`
- [X] T069 [P] [US4] Implementar o cache do snapshot com espera longa, recuo de 1 s a 30 s, gravação em `/data/gateway/snapshot.json` e restauração na subida em `internal/gateway/snapshot.go`; sem snapshot, responder `503` aos hosts
- [X] T070 [P] [US4] Implementar as rotas reservadas `/_averitor/callback`, `/_averitor/logout` e `/_averitor/health` e o heartbeat de 30 s em `internal/gateway/reserved.go`
- [X] T071 [US4] Adicionar o subcomando `gateway` (variáveis `AVERITOR_GATEWAY_*` de `contracts/gateway.md`) em `cmd/averitor/main.go`
- [X] T072 [US4] Implementar o job de saúde do acesso em `internal/scheduler/gateway_job.go`: alerta `app_login_unavailable` se há apps `protected` e o provedor não está configurado ou falha na descoberta, ou se o heartbeat do gateway faltou por 3 min; indicador `gateway.receivingTraffic` por host no `GET /apps/{id}/publication`
- [X] T073 [P] [US4] Adicionar o serviço `gateway` ao `deploy/compose.coolify.yaml` e documentar a topologia (hosts dos apps para o ingresso e o gateway, Traefik só alcançável pelo gateway, `/internal/gateway/*` fora do ingresso, rotação dos segredos, limite de revogação com o Averitor parado) em `deploy/README.md`
- [X] T074 [P] [US4] Acrescentar tipos e métodos de acesso em `web/src/api/types.ts` e `web/src/api/client.ts`
- [X] T075 [US4] Criar `web/src/components/AccessPanel.ts` (visibilidade, aviso e confirmação para tornar público, selo "Público", concessões por e-mail, indicador "Protegido e recebendo tráfego") integrado a `web/src/pages/AppsPage.ts`
- [X] T076 [P] [US4] Criar a página de acesso negado em `web/src/pages/AppDeniedPage.ts` e a rota `/apps-auth/denied` em `web/src/router.ts`
- [X] T077 [P] [US4] Acrescentar em `web/src/pages/SettingsPage.ts` a escolha do login dos apps, o endereço de retorno `{PublicURL}/apps-auth/callback` com botão de copiar e os campos `appSessionHours` e `revocationMinutes`, com os textos em `web/src/i18n/pt-BR.json`
- [X] T078 [P] [US4] Test: painel de acesso, tela de acesso negado e acessibilidade em `tests/e2e/app_access.spec.ts`
- [X] T079 [US4] Ajustar `scripts/decoupling-check.sh` e `tests/integration/decoupling_test.go` para parar só o Averitor e manter o gateway, conferindo apps protegidos (com sessão) e públicos (FR-032)

**Checkpoint**: US4 funcional e testável sozinha (cenários 4, 5 e 8)

---

## Phase 7: User Story 5 - Liberar a gestão da publicação para os membros da área (Priority: P2)

**Goal**: o admin libera, app a app (como o terminal), variáveis, republicar/reiniciar/voltar versão e progresso/logs aos membros; acesso e exposição pública continuam só do admin.

**Independent Test**: com a liberação ligada, o membro altera uma variável e republica; sem ela, não vê a seção e a chamada direta responde `forbidden`; nunca vê segredo nem a aba de acesso (quickstart, cenário 6).

- [X] T080 [US5] Aceitar `publicationMgmtEnabled` em `PATCH /apps/{id}` (só admin), auditar `app.publication_mgmt` e devolvê-lo na listagem do admin em `internal/api/apps_handlers.go`
- [X] T081 [US5] Devolver `canManagePublication`, `publicationState` e `visibility` em `GET /my/apps` (e o estado simples a qualquer membro, sem rotas de gestão) em `internal/workspaces/service.go`
- [X] T082 [US5] Garantir no guard e nas rotas de `internal/api/publication_handlers.go` que valor de segredo nunca é devolvido ao membro liberado e que as rotas de acesso, visibilidade e exclusão exigem admin, mesmo com a liberação ligada (FR-030, FR-034)
- [X] T083 [P] [US5] Test de integração: liberação ligada e desligada, membro removido da área, `GET`/`PUT` de gestão e de acesso por membro, chamada direta recusada, auditoria com o nome do membro em `tests/integration/publication_release_test.go`
- [X] T084 [US5] Adicionar o interruptor "Gestão da publicação" ao lado do terminal em `web/src/pages/AppsPage.ts`
- [X] T085 [US5] Mostrar o estado simples da publicação e, quando `canManagePublication`, o `PublicationPanel` sem a aba de acesso em `web/src/pages/MyAppsPage.ts`
- [X] T086 [P] [US5] Acrescentar os textos de liberação em `web/src/i18n/pt-BR.json`
- [X] T087 [P] [US5] Test: membro com e sem liberação, ausência de Acesso e Excluir, acessibilidade em `tests/e2e/publication_panel.spec.ts`

**Checkpoint**: US5 funcional (cenário 6)

---

## Phase 8: User Story 6 - Republicar, reiniciar e voltar à versão anterior (Priority: P2)

**Goal**: admin e membros liberados republicam o último código, reiniciam e voltam a uma versão anterior bem-sucedida pelo portal.

**Independent Test**: após duas publicações, voltar à primeira serve a versão antiga e mostra "Versão fixada"; novo push não publica enquanto fixado; "Voltar a seguir o código mais recente" publica o último commit (quickstart, cenário 7).

- [X] T088 [P] [US6] Test de contrato do Coolify para `PinCommit` (fixa `git_commit_sha`, vazio restaura o ramo) e `Capabilities().PinnedCommit` em `tests/contract/coolify_test.go`
- [X] T089 [P] [US6] Test de integração: `deploy` manual, `409 publication.in_progress`, `409 publication.pinned`, `rollback` só de publicação bem-sucedida (`publication.not_rollbackable`), `unpin`, push ignorado enquanto fixado, auditoria em `tests/integration/publication_rollback_test.go`
- [X] T090 [US6] Implementar `PinCommit` (conforme V4) em `internal/providers/publisher/coolify/coolify.go`
- [X] T091 [US6] Implementar em `internal/publications/service.go` as ações `Deploy` (recusa se há publicação em andamento ou commit fixado; recusa se `MissingRequired` de `internal/appenv/service.go` aponta variáveis obrigatórias sem valor, informando quais), `Restart`, `Rollback` (exige `confirm`; fixa o commit da publicação escolhida, grava `apps.pinned_commit` e publica) e `Unpin`, com as origens `manual`, `rollback` e `unpin`
- [X] T092 [US6] Acrescentar a diferença de commit fixado à deriva em `internal/appenv/drift.go`
- [X] T093 [US6] Implementar as rotas `POST /apps/{id}/publication/deploy`, `restart`, `rollback` e `unpin` em `internal/api/publication_handlers.go`, com auditoria `publication.start`, `publication.restart`, `publication.rollback` e `publication.unpin`
- [X] T094 [US6] Acrescentar ao `web/src/components/PublicationPanel.ts` os botões "Republicar", "Reiniciar", "Voltar para esta versão" (confirmação com o aviso de compatibilidade de dados), a faixa "Versão fixada" e "Voltar a seguir o código mais recente"; esconder o que `PublisherCapabilities` não oferece
- [X] T095 [P] [US6] Acrescentar os textos em `web/src/i18n/pt-BR.json`
- [X] T096 [P] [US6] Test: ações de publicação, versão fixada e acessibilidade em `tests/e2e/publication_panel.spec.ts`

**Checkpoint**: todas as histórias funcionais (cenários 1 a 9)

---

## Phase 9: Polish & Cross-Cutting Concerns

- [X] T097 [P] Test: orçamento de memória do gateway (500 hosts, meta de menos de 64 MB) e do Averitor com a feature (menos de 512 MB) em `tests/memory/rss_test.go`
- [X] T098 [P] Verificar que nenhum texto fixo entrou em `web/src` e que os catálogos estão completos (`tests/e2e/i18n_lint.spec.ts`)
- [X] T099 [P] Test: auditoria cobre todas as ações novas de `data-model.md` em `tests/integration/audit_coverage_test.go`
- [X] T100 [P] Atualizar `docs/providers.md` com `Publisher` ampliado, `PublisherCapabilities` e `ReadFile`, e `docs/release-checklist.md` com a topologia do gateway, os segredos `AVERITOR_GATEWAY_*` e a verificação dos cenários 4 e 8
- [X] T101 [P] Atualizar o conjunto de ordem de provisionamento em `specs/001-workspace-governance-platform/contracts/provider-adapters.md` com a leitura das variáveis e `visibility = 'protected'` (referência cruzada para a 002)
- [ ] T102 Executar e ajustar os 9 cenários de `specs/002-publishing-management/quickstart.md` contra um ambiente real e registrar o resultado em `specs/002-publishing-management/research.md`
- [X] T103 Revisar a segurança (OWASP Top 10): redirecionamento aberto em `rd`, CSRF no handshake, XSS nos registros exibidos, SSRF em `gatewayUpstream`, validação de e-mail e de nomes, limites de tamanho dos corpos, em `internal/appaccess/`, `internal/gateway/`, `internal/api/publication_handlers.go` e `internal/api/appaccess_handlers.go`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup/Gates (Phase 1)**: T001 e T003 bloqueiam o código; T002 bloqueia apenas T047 (US3)
- **Foundational (Phase 2)**: depende da Fase 1; bloqueia todas as histórias
- **US1 (Phase 3)**: depende da Fase 2; é o primeiro incremento (MVP)
- **US2 (Phase 4)**: depende da Fase 2 (publicações, máscara, guard); independente de US1, mas o painel (T041) estende o de US1 (T030)
- **US3 (Phase 5)**: depende de US2 (`Tracker`, `publications`) e de T008 (`pinned_commit`)
- **US4 (Phase 6)**: depende só da Fase 2; pode correr em paralelo a US1 a US3; T075 e T077 estendem `AppsPage.ts` e `SettingsPage.ts`
- **US5 (Phase 7)**: depende do guard (T014) e dos painéis de US1 e US2
- **US6 (Phase 8)**: depende de US2 (`ListDeployments`, `Tracker`) e de US3 (T050 respeita `pinned_commit`)
- **Polish (Phase 9)**: depende das histórias desejadas

### Dentro de cada história

- Testes (marcados "Test") antes da implementação correspondente, falhando primeiro
- Adaptadores antes de serviços; serviços antes de rotas; rotas antes da interface
- `coolify.go` é editado por US1, US2 e US6: executar na ordem T021 → T035 → T090 (mesmo arquivo, sem [P] entre elas)
- `publication_handlers.go` e `PublicationPanel.ts` são editados por várias histórias: executar na ordem das fases

### Parallel Opportunities

- Fase 2: T007, T008, T009, T010, T013 e T015 em paralelo (arquivos diferentes) depois de T006 e T011
- US1: T016 a T019 juntos; T020 e T022 juntos; T029 e T031 e T032 juntos
- US2: T033 e T034 juntos; T040 e T042 e T043 juntos
- US3: T044 e T045 juntos; T046, T048 e T049 juntos
- US4: T055 a T057 juntos; T058, T059, T060, T066, T068, T069, T070, T073, T074, T076, T077 e T078 em paralelo
- US4 inteira em paralelo a US1 a US3 com outra pessoa

### Parallel Example: User Story 1

```text
Em paralelo: T016 (compose_test), T017 (coolify_test), T018 (ReadFile test), T019 (integração)
Em paralelo: T020 (ReadFile nos adaptadores), T022 (compose.go)
Depois, em sequência: T021 → T023 → T024 → T025 → T026 → T027 → T028
Em paralelo: T029 (API do front), T031 (i18n), T032 (e2e); depois T030 (painel)
```

---

## Implementation Strategy

### MVP First (P1: US1, US2 e US3)

1. Fase 1 (portões T001 a T003) e Fase 2.
2. US1: o admin deixa de abrir o Coolify para variáveis (validar o cenário 1).
3. US2: progresso e log de erro (cenário 2).
4. US3: auditoria dos envios (cenário 3). **Parar e validar o MVP** (P1 completo).

### Incremental Delivery

1. MVP (P1) em produção em modo `unmanaged`: nenhum app muda de comportamento e nenhuma emenda E2/E3 é usada ainda além do guard.
2. US4 (gateway e login dos apps) em um app piloto, depois ampliar; exige o gateway no compose e a rota do túnel (cenários 4, 5 e 8).
3. US5 (liberação) e US6 (republicar e voltar versão) como incrementos independentes.

### Parallel Team Strategy

- Pessoa A: Fase 2 e depois US1 → US2 → US3 → US6
- Pessoa B: US4 (gateway e acesso) em paralelo, a partir do fim da Fase 2
- Pessoa C: interface (painéis, i18n, e2e) acompanhando as histórias de A e B

---

## Notes

- Tarefas [P] = arquivos diferentes e sem dependência de tarefas incompletas
- Cada história deve ser testável sozinha antes de passar à seguinte
- Fazer commit a cada tarefa ou grupo lógico
- Nenhuma tarefa grava segredo em tela, log, erro ou auditoria; valores nunca entram em `details` da auditoria
- Textos de interface sempre por `web/src/i18n/pt-BR.json`
