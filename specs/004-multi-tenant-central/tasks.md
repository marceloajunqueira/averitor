---

description: "Lista de tarefas do Averitor: Multi-Tenant com Central de Administração"
---

# Tasks: Multi-Tenant com Central de Administração

**Input**: documentos de design em `/specs/004-multi-tenant-central/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição (Fluxo de Desenvolvimento e Qualidade) exige testes de integração para
etapas e adaptadores, medição de memória e acessibilidade, e o plano lista isolamento entre tenants, proxy de IA,
migração da instalação atual e limites sob concorrência como propriedades obrigatórias. Por isso este arquivo inclui os
testes, marcados como "Test", **antes** da implementação de cada história (devem falhar primeiro). Demais testes de
unidade são opcionais.

**Organization**: tarefas agrupadas por user story, na **ordem de prioridade** da spec e respeitando as dependências:
US8 núcleo (P1, MVP: a atualização segura das instalações atuais), US2 e US1 (P1, o multi-tenant), US4, US5, US3, US7 e
US6 (P2), e a continuação de US8 (conversão e importação, que dependem do multi-tenant). Numeração das histórias: US1
Super admin cadastra e administra tenants; US2 Acesso por subdomínio e central restrita; US3 Limites globais e planos;
US4 Tela de operação global; US5 Fila global; US6 Dados segregados; US7 Proxy de IA geral; US8 Instalação standalone.

**Aviso**: o ambiente em que este arquivo foi escrito **não tem Go instalado**. Toda tarefa de código termina, na
implementação, com `go build ./...`, `go vet ./...` e os testes da área; as de front-end, com `npm run build`, `npm test`
em `web/` e o Playwright de `tests/e2e/` quando houver cenário. Os fatos que dependem de terceiros ou de medição estão nos
**portões** da Fase 1 e em "Pontos em aberto" de `research.md`.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US8 conforme spec.md
- Caminhos exatos nas descrições; restrições do `data-model.md` citadas literalmente

## Path Conventions

Aplicação web em um único repositório (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `tests/`, `docs/`. Os pacotes
novos são `internal/platformdb`, `internal/platform`, `internal/tenantlimits`, `internal/aiproxy` e
`internal/tenantexport`.

---

## Phase 1: Setup e portões (Gates)

**Purpose**: emenda da constituição, validações técnicas e esqueleto que bloqueiam o restante

**⚠️ CRITICAL**: T001 bloqueia todo o restante (o plano só segue com a emenda registrada). T002 bloqueia T065 a T067; T003
bloqueia T110; T004 é a linha de base de T148; T005 bloqueia T110. Registrar cada resultado no `research.md`, em "Pontos em
aberto".

- [x] T001 Emendar a constituição para a v1.3.0 (MINOR) em `.specify/memory/constitution.md`: no princípio VII, dois modos
      (*standalone* e *multi-tenant*, mesmo código e mesma estrutura de dados, conversão sem perda) e segregação com chave
      própria por tenant; no princípio V, "a chave real de um provedor de IA MUST NOT ser entregue a um ambiente de edição e
      todo tráfego de IA dos ambientes MUST passar pelo proxy da plataforma"; nas Restrições Técnicas, o perfil `super admin`
      (só na plataforma; acumulado pelo admin no standalone) e "até 20 tenants na mesma instalação" no porte de referência;
      atualizar o relatório de impacto e a versão (`**Version**: 1.3.0`, `**Last Amended**: 2026-10-20`). Texto base em
      `plan.md`, seção "Emenda da constituição (v1.3.0)"
- [x] T002 [P] Gate: conferir na documentação oficial do Coolify da versão em uso (e no servidor de teste, se houver) o
      endpoint e o método para **parar** e **iniciar** um aplicativo; registrar caminhos, parâmetros e códigos de resposta
      em `specs/004-multi-tenant-central/research.md` (R11) e, se divergirem, ajustar `contracts/internal-interfaces.md` §6
- [x] T003 [P] Gate: com o agente OpenCode apontando para um provedor falso que registra requisições, listar os caminhos e
      cabeçalhos que ele usa (chat, responses, embeddings, modelos, Azure) e atualizar a tabela "Rotas aceitas" de
      `specs/004-multi-tenant-central/contracts/ai-proxy.md`
- [x] T004 [P] Gate: medir o pico de memória residente do plano de controle **antes** da mudança com
      `tests/memory/rss_test.go` e registrar a linha de base e a data em `docs/release-checklist.md`
- [x] T005 [P] Gate: ler a regra de validação de `BaseURL` em `internal/aikeys/aikeys.go` e registrar em `research.md` (R8)
      o que ela recusa hoje (endereços internos, loopback, esquemas); listar o que falta para a chave da plataforma
- [x] T006 [P] Criar o esqueleto dos pacotes novos com comentário de pacote em português: `internal/platformdb/doc.go`,
      `internal/platform/doc.go`, `internal/tenantlimits/doc.go`, `internal/aiproxy/doc.go`,
      `internal/tenantexport/doc.go`
- [x] T007 [P] Criar o auxiliar de teste `internal/db/legacyfixture/legacyfixture.go` (pacote à parte de `dbtest`, para não
      criar ciclo de importação com os pacotes que ele usa) que monta um `averitor.db` no formato da
      instalação atual (todas as migrações até `0023`) com uma organização, pessoas, áreas, receitas, apps, uma chave de IA
      cifrada com a chave mestra pura e uma conexão de Git, e o coloca em um `DATA_DIR` temporário (usado por T016, T032,
      T133 e T137)

**Checkpoint**: constituição emendada, portões registrados, pacotes criados.

---

## Phase 2: Foundational (pré-requisitos bloqueantes)

**Purpose**: banco por tenant roteado pelo contexto, `platform.db`, migração da instalação atual, chaves por tenant,
configuração e modo, resolvedor de host, atributo de tenant na fila e nas tarefas

**⚠️ CRITICAL**: nenhuma história começa antes desta fase. O app atual precisa continuar rodando igual ao fim dela (modo
padrão `standalone`).

### Banco roteado e plataforma

- [x] T008 [P] Test: `internal/db/pool_test.go` com (a) duas goroutines de tenants diferentes nunca compartilham conexão,
      (b) consulta sem tenant no contexto falha com `db.ErrNoTenant`, (c) o fechamento do LRU não interrompe transação em
      andamento, (d) o teto `TENANT_DB_OPEN` é respeitado, (e) `Pool.MigrateAll` devolve a falha de um tenant sem impedir os
      outros
- [x] T009 Em `internal/db/db.go`: criar a interface `db.Conn` com `ExecContext`, `QueryContext`, `QueryRowContext`,
      `BeginTx` e `Conn` (contrato em `contracts/internal-interfaces.md` §1), trocar `DB.Read`/`DB.Write` de `*sql.DB` para
      `db.Conn`, e extrair `OpenFS(ctx, path, fsys fs.FS, dir string)` de `Open` (que passa a chamá-la com as migrações
      embutidas atuais) para que a plataforma use outro diretório de migrações
- [x] T010 Em `internal/db/pool.go`: implementar `routedConn` (lê o tenant com `orgctx.ID(ctx)`, falha com `ErrNoTenant`) e
      `Pool` com `NewPool(root, PoolOptions)`, abertura sob demanda de `tenants/<id>/tenant.db`, LRU com `TENANT_DB_OPEN`
      (padrão 16), fechamento após 5 minutos ocioso, `Pool.With`, `Pool.MigrateAll(ctx, parallel)`; para bancos de tenant
      usar `cache_size(-2048)` e 2 conexões de leitura (valores a validar com T148)
- [x] T011 Ajustar os usos que exigem `*sql.DB` para a interface: `internal/workspaces/lock.go` (`read(ctx, db.Conn, wsID)`),
      `cmd/averitor/main.go` (mapa `DBs` do coletor de métricas) e `db.apply` (`Write.Conn`); compilar o projeto inteiro
- [x] T012 [P] Test: `internal/db/nosqldb_test.go` que varre `internal/` e `cmd/` e falha se algum arquivo fora de
      `internal/db` e `internal/platformdb` declarar `*sql.DB` para banco de tenant (impede contornar o roteamento)
- [x] T013 Em `internal/platformdb/platformdb.go`: `Open(ctx, dataDir)` abre `platform.db` com `db.OpenFS` e
      `internal/platformdb/migrations/*.sql` embutidas, com uma conexão de escrita e várias de leitura (mesmas opções do
      `db.Open`)
- [x] T014 Em `internal/platformdb/migrations/0001_base.sql`: `install_meta(key PK, value)`, `platform_settings(key PK,
      value JSON)`, `tenants(id PK = orgs.id, slug UNIQUE, name, state CHECK IN ('provisioning','active','suspended',
      'removing','migration_failed','removed'), company JSON, plan_id NULL, legacy_keys INT, schema_version,
      suspend_reason, suspended_at, removal_requested_at, removal_due_at, created_at, created_by)`, `tenant_hosts(host PK,
      tenant_id, kind CHECK IN ('primary','alias'), expires_at NULL, created_at)` (um `primary` por tenant; `host` único),
      `slug_reservations(slug PK, tenant_id, reserved_until)`, `platform_audit(id PK, ts, actor_email, action, tenant_id
      NULL, target_type, target_id, reason, details JSON)`, `platform_alerts(id PK, kind CHECK IN ('server_capacity',
      'limits_overcommit','tenant_over_limit','migration_failed','ai_platform_quota','ai_proxy_down','job_failing',
      'legacy_ai_keys'), tenant_id NULL, severity, message_key, params JSON, created_at, read_at)` e `job_runs(tenant_id,
      job, last_started_at, last_ok_at, last_error, duration_ms, PK(tenant_id, job))`
- [x] T015 Em `internal/platformdb/legacy.go`: migração da instalação atual, idempotente: se existe `averitor.db` e não
      existe `platform.db`, criar `platform.db`; copiar o banco com `VACUUM INTO` para `tenants/<orgId>/tenant.db` (o `orgId`
      existente é o id do tenant); conferir `PRAGMA integrity_check` e a contagem de linhas das tabelas principais; só então
      renomear o original para `averitor.db.pre-004` (nunca apagar); registrar o tenant `legacy` (`slug` derivado do domínio de
      `PUBLIC_URL`, `state='active'`, `legacy_keys=1`, host `primary`) e gravar `install_meta.mode='standalone'`; falha antes do
      renomear deixa o `averitor.db` intacto
- [x] T016 [P] Test: `internal/platformdb/legacy_test.go` com o fixture de T007: sucesso, falha injetada em cada passo
      (cópia, conferência, renomeação) seguida de nova subida sem duplicar e sem perder dados, e preservação das linhas

### Segredos por tenant

- [x] T017 [P] Test: `internal/secrets/keyring_test.go`: a mesma chave mestra gera chaves diferentes por tenant; um valor
      selado no tenant A não abre no tenant B (`secrets.ErrForeignKey`); tenant com `legacy` abre valor selado só com a chave
      mestra pura e grava novos com a chave derivada; plataforma tem a própria chave
- [x] T018 Em `internal/secrets/keyring.go`: `Keyring` com `ForTenant(id, legacy)`, `Platform()` e `Sealer()` (HKDF-SHA256 de
      `golang.org/x/crypto/hkdf`, `salt="averitor/tenant/v1"`, `info=tenantId`, plataforma `info="platform"`); transformar
      `Sealer` em interface `Seal(ctx, plain)`/`Open(ctx, sealed)`; manter `secrets.New(master)` devolvendo o `Keyring`
- [x] T019 [P] Migrar `internal/appenv/repo.go` para o `Sealer` com `ctx` (5 usos de `Seal`/`Open`)
- [x] T020 [P] Migrar `internal/gittokens/gittokens.go` para o `Sealer` com `ctx`
- [x] T021 [P] Migrar `internal/connections/service.go` para o `Sealer` com `ctx`
- [x] T022 [P] Migrar `internal/aikeys/aikeys.go` para o `Sealer` com `ctx`
- [x] T023 [P] Migrar `internal/provisioning/keys.go` para o `Sealer` com `ctx`
- [x] T024 Em `internal/auth/session.go`: a chave de assinatura passa a vir do `Keyring` por tenant (o tenant `legacy`
      mantém `sha256("averitor/session/"+chave)`, para as sessões atuais continuarem válidas); teste em
      `internal/auth/session_test.go`: cookie de um tenant não valida em outro e sessão antiga do `legacy` segue válida

### Configuração, modo e hosts

- [x] T025 Em `internal/config/config.go` e `config_test.go`: ler `AVERITOR_MODE`, `SUPER_ADMIN_EMAILS`, `TENANT_DOMAIN`
      (padrão: host de `PUBLIC_URL`), `TENANT_DB_OPEN` (padrão 16), `AI_PROXY_ADDR` (padrão `:8090`) e
      `SERVER_PROTECT_PERCENT` (padrão 90) com as validações de `contracts/configuration.md`: modo desconhecido, item da
      lista que não é e-mail, `TENANT_DB_OPEN < 2`, percentual fora de 50 a 99, `AI_PROXY_ADDR` igual à porta do portal,
      multi-tenant com lista vazia e sem `BOOTSTRAP_ADMIN_EMAIL` (recusa subir)
- [x] T026 Em `internal/platform/mode.go`: `Mode` (`standalone`/`multi-tenant`) persistido em `install_meta`; o
      `AVERITOR_MODE` só vale na primeira subida; conflito entre o definido e o gravado recusa subir com mensagem clara;
      teste em `internal/platform/mode_test.go`
- [x] T027 Em `internal/platform/hosts.go`: `HostIndex` (cache `host → tenant, kind, estado`, `Classify(host)` que ignora a
      porta, invalidação) e `HostResolver` que implementa `orgctx.Resolver`; erros tipados `ErrUnknownHost`,
      `ErrTenantSuspended`, `ErrTenantRemoved`; teste em `hosts_test.go` (a leitura do banco entra em T048)

### Fila e agendador por tenant

- [x] T028 Em `internal/jobs/queue.go` e `queue_test.go`: atributo de tenant no trabalho: `SubmitFor(tenantID, class, key,
      fn)`, `Submit` antigo como `SubmitFor("", …)`, `CancelQueued(tenantID, class, key)`, `CancelTenant(tenantID)` e
      `Snapshot()` com tenant, classe, estado e posição; os testes existentes continuam passando (o rodízio entra em T087)
- [x] T029 Trocar `Submit` por `SubmitFor` com o tenant do `ctx` nos chamadores: `internal/provisioning/engine.go`,
      `internal/workspaces/service.go`, `internal/apps/delete.go`
- [x] T030 Em `internal/scheduler/scheduler.go` e `scheduler_test.go`: `RegisterPerTenant(name, every, timeout, tenants,
      fn)` que roda `fn` por tenant `active` com `orgctx.With`, pool de 2, timeout, recuperação de pânico e registro em
      `job_runs`; teste: a falha e a lentidão forçadas em um tenant não atrasam os outros (SC-019)

### Esquema do tenant

- [x] T031 Em `internal/db/migrations/0024_tenant_mode.sql` (com `-- migrate:foreign-keys-off` onde recriar tabela): em
      `users` acrescentar `kind TEXT NOT NULL DEFAULT 'person' CHECK (kind IN ('person','support'))` e `support_email TEXT`;
      em `sessions`, `scope TEXT NOT NULL DEFAULT 'full' CHECK (scope IN ('full','bootstrap'))` e `support_session_id TEXT`;
      em `audit_log`, `via_support INTEGER NOT NULL DEFAULT 0` e `support_email TEXT NOT NULL DEFAULT ''`; em `workspaces`,
      `stop_reason TEXT NOT NULL DEFAULT ''` e `stopped_at TEXT`; recriar `alerts` para o `CHECK` de `kind` aceitar também
      `'tenant_limit_80'`, `'tenant_limit_100'`, `'workspace_hard_limit'`, `'ai_cap'`, `'ai_platform_quota'`,
      `'legacy_ai_key'`, `'tenant_suspended'`; teste em `internal/db/migration_tenant_mode_test.go` no padrão dos
      `migration_*_test.go`

**Checkpoint**: o banco é roteado por tenant, a plataforma e a migração da instalação atual existem, as chaves são por
tenant e a fila e o agendador conhecem o tenant. Nada de interface mudou.

---

## Phase 3: User Story 8 - Instalação standalone com um único tenant, núcleo (Priority: P1) 🎯 MVP

**Goal**: o administrador de uma instalação dedicada acumula o perfil de super admin e vê servidor, fila e limites no mesmo
portal, sem o conceito de tenant; uma instalação atual é atualizada sem nenhuma ação manual.

**Independent Test**: Cenário 1 do [quickstart.md](quickstart.md): atualizar um `DATA_DIR` legado e confirmar mesmo login,
mesmas sessões, mesmos dados, `averitor.db.pre-004` preservado e interrupção retomável; entrar como admin e ver a operação;
confirmar que nenhum texto menciona "tenant".

### Tests (devem falhar antes da implementação)

- [x] T032 [P] [US8] Test: `tests/integration/legacy_upgrade_test.go` com o fixture de T007: sobe em `standalone`, cria
      `platform.db` e `tenants/<orgId>/tenant.db`, mantém login e sessões antigas, abre segredos cifrados com a chave
      mestra pura, e a tarefa `reselar-segredos` os regrava com a chave derivada sem perder nenhum (SC-010)
- [x] T033 [P] [US8] Test: `internal/api/standalone_test.go`: no modo standalone as rotas `/api/v1/central/*` respondem
      `404`, `/api/v1/me` traz `mode:"standalone"` e `platform:true` para o admin e `platform:false` para `user`, e nenhuma
      resposta de API traz o campo de tenant

### Implementation

- [x] T034 [US8] Em `cmd/averitor/main.go`: abrir `platformdb` e o `Pool`, rodar a migração da instalação atual (T015) e
      `Pool.MigrateAll`, gravar o modo, escolher o resolvedor (`orgctx.Single` do tenant `legacy` no standalone), construir o
      `Keyring` e passar a cada serviço o `*db.DB` do `Pool` (no lugar do banco único) e o `Sealer`; `EnsureDefault`/
      `EnsureBootstrapAdmin` passam a usar o tenant `legacy`; o app segue igual
- [x] T035 [US8] (feito como `requirePlatform` em `internal/api/router.go`, com `Guards.Platform`; a autorização por sessão da central entra em T050) Em `internal/platform/authorize.go`: `Authorize(ctx, r)` devolve a capacidade `platform.*`: no standalone,
      o admin do tenant; no multi-tenant, o super admin da `central_sessions` (T047) e só no host da central; teste em
      `authorize_test.go`
- [x] T036 [US8] Em `internal/api/router.go` e `internal/api/platform_routes.go`: montar o grupo `/api/v1/platform/*` com o
      guarda `PlatformAuth` (T035); os handlers entram em T081, T088 e T117
- [x] T037 [US8] Em `internal/api/auth_handlers.go`: `GET /api/v1/me` acrescenta `mode`, `tenantState`, `platform` e
      `support` (contrato em `contracts/api.md`, "API do tenant")
- [x] T038 [US8] Em `internal/secrets/inventory.go`: inventário das colunas cifradas (`ai_keys.api_key_enc`,
      `connections.credentials_enc`, `git_tokens.*_enc`, chaves de implantação de `provisioning`, valores secretos de
      `appenv`), e em `internal/platform/reseal.go` a tarefa global `reselar-segredos` que percorre o inventário, regrava
      com a chave derivada e limpa `tenants.legacy_keys` ao zerar os valores antigos; teste em `reseal_test.go`
- [x] T039 [P] [US8] Em `web/src/components/nav.ts`, `web/src/components/AdminShell.ts` e `web/src/api/`: tipo do `me` com
      `mode`/`platform`; no standalone, o menu do admin mostra Operação, Fila, Limites e IA sem o rótulo "tenant"; teste
      vitest em `web/src/components/nav.test.ts`
- [x] T040 [P] [US8] Test: `tests/e2e/standalone_admin.spec.ts`: admin entra no domínio único, vê a administração da empresa
      e a operação, nenhum texto da interface contém "tenant" (SC-014), `user` não vê operação
- [x] T041 [P] [US8] Em `deploy/README.md`: seção "Modos de instalação" (standalone, padrão e compatibilidade, nada
      novo a configurar na atualização) e em `docs/` o aviso do `averitor.db.pre-004`

**Checkpoint**: a instalação atual atualiza sozinha para standalone e o admin acumula o perfil de plataforma. Pode ser
entregue como atualização segura (MVP).

---

## Phase 4: User Story 2 - Acesso por subdomínio e central restrita (Priority: P1)

**Goal**: cada tenant num subdomínio, tráfego pelo gateway, central só no domínio principal e só para super admins, com
sessões isoladas e sessão de suporte auditada.

**Independent Test**: Cenários 2 (passos 1 e 2) e 3 do quickstart: central acessível só a super admins; `acme` e `beta`
mostram só os próprios dados e marcas; host desconhecido mostra a página neutra; a sessão de um subdomínio não vale em outro.

### Tests (devem falhar antes da implementação)

- [x] T042 [P] [US2] Test: `tests/contract/gateway_portals_test.go`: snapshot com `Portals`; host desconhecido recebe a
      página neutra sem tocar o plano de controle; host de tenant e da central são encaminhados com o `Host` intacto; rota
      `Suspended` mostra "aplicativo indisponível" até para `public`; gateway antigo ignora os campos novos
- [ ] T043 [P] [US2] Test: `tests/integration/isolation_test.go` (Cenário 3): cookie copiado entre subdomínios e na central
      > Feito em 2026-10-21: coberto por `tests/memory/multi_tenant_boot_test.go` (servidor real): cookie do alfa no beta e na central dá 401, convite do alfa no beta é recusado; falta o teste dedicado em `tests/integration`.
      não vale; cookie forjado não vale; admin de tenant na central recebe `403` sem listar tenants;
      `/api/v1/central/*` no host do tenant é `404`; identificador de app de outro tenant é `404` e a tentativa é registrada
      (FR-028)
- [x] T044 [P] [US2] Test: `internal/auth/cookie_test.go`: varre todos os `Set-Cookie` emitidos e falha se algum define
      `Domain` (cookies só do host)

### Implementation

- [x] T045 [US2] Em `internal/platformdb/migrations/0002_central.sql`: `super_admins(email PK minúsculas, display_name,
      source CHECK IN ('env','registered'), created_by, created_at, disabled_at)`, `central_sessions(id PK hash, email FK,
      created_at, expires_at, user_agent)` e `central_login(id PK, kind, config JSON, secret_enc BLOB, enabled)` (no máximo
      um ativo)
- [x] T046 [US2] Em `internal/platform/superadmins.go`: `SuperAdmins` com os fixos (`SUPER_ADMIN_EMAILS` mais
      `BOOTSTRAP_ADMIN_EMAIL` como primeiro item, sem duplicar) reaplicados a cada subida e os cadastrados; regras: `env` não
      é removível nem rebaixável pela central, não se remove o último, e cadastrado só é removível por outro super admin;
      auditoria de cada inclusão e remoção; teste em `superadmins_test.go`
- [x] T047 [US2] Em `internal/platform/centrallogin.go` e `internal/api/central_auth_handlers.go`: provedor OIDC da central
      guardado em `central_login` (segredo cifrado com a chave `platform`), reaproveitando `internal/auth/oidc.go`;
      `central_sessions` com cookie próprio do host da central; o e-mail do login precisa estar em `super_admins`; enquanto
      não houver provedor, o `BOOTSTRAP_TOKEN` abre a sessão só dos fixos e deixa de valer ao ativar o provedor; rotas
      `/central/auth/login|callback|logout`, `GET/PUT /central/login/config` e `POST /central/login/test`
- [x] T048 [US2] Em `internal/platform/hosts.go`: carregar `tenant_hosts`, invalidar o cache a cada mudança, tratar `primary`
      e `alias` (com `expires_at`), e classificar o host da central (host de `PUBLIC_URL`) e os hosts `<slug>.<TENANT_DOMAIN>`
- [x] T049 [US2] Em `internal/api/router.go` e `internal/api/hostclass.go`: despachante por classe de host que monta as rotas
      `/api/v1/central/*` e a SPA da central **só** no host da central e as rotas de tenant só nos hosts de tenant;
      host desconhecido recebe a página neutra; tenant suspenso carrega a SPA de "Ambiente suspenso" (T072)
- [x] T050 [US2] Em `internal/api/central.go` (guarda e rotas): guarda `CentralAuth` e `GET /central/me` →
      `{email, displayName, source}` (`401` sem sessão; `403` se o e-mail não é super admin), `GET/POST /central/super-admins`
      e `DELETE /central/super-admins/{email}` com os erros `superadmin.invalid_email`, `superadmin.exists`,
      `superadmin.fixed`, `superadmin.last`
- [x] T051 [P] [US2] Em `internal/gateway/snapshot.go` e `internal/gateway/server.go`: acrescentar `Portals
      map[string]PortalRoute{Kind, TenantID, State, Upstream}`, `Route.TenantID` e `Route.Suspended`; página neutra para host
      fora de `Portals` e `Routes`; "aplicativo indisponível" para `Suspended` inclusive `public`; manter o `ETag` e a
      compatibilidade (contrato em `contracts/internal-interfaces.md` §7)
- [x] T052 [US2] Em `internal/appaccess/service.go` e `internal/api/appaccess_handlers.go`: `SnapshotAll` une os snapshots
      de todos os tenants e os hosts de portal; a versão sobe a cada mudança de qualquer tenant; `GET /internal/gateway/snapshot`
      e o *long poll* passam a usar a união
- [x] T053 [US2] Em `internal/auth/` e `internal/api/auth_handlers.go`: sessões válidas só no host em que foram criadas (e
      a da central só na central): o cookie é `host-only` e a assinatura é por tenant (T024); o login de cada tenant mantém o
      próprio provedor e as contas independentes por tenant para o mesmo e-mail (FR-013)
- [x] T054 [US2] Sessão de suporte: `internal/platformdb/migrations/0003_support.sql` (`support_sessions(id PK, tenant_id,
      > Feito em 2026-10-21: a migração da plataforma é `0004_support.sql` (a `0003` já era dos convites); o esquema do tenant (`users.kind`, `sessions.support_session_id`, `audit_log.via_support`) já vinha da `0024`. Ticket, expiração, `POST /central/tenants/{id}/support-session`, `DELETE /central/support-sessions/{id}`, entrada `GET /auth/support`, botão na central e testes (`support_test.go`, servidor real).
      super_admin_email, started_at, last_seen_at, expires_at, ended_at, ended_by, ticket_hash, ticket_used_at)`),
      `internal/platform/support.go` (ticket de uso único de 120 s; expira por inatividade de 30 min e por 4 h, valores de
      `platform_settings`), `POST /central/tenants/{id}/support-session` e `DELETE /central/support-sessions/{id}`, e a
      troca do ticket no host do tenant em `internal/api/support_handlers.go`, que cria um usuário virtual `kind='support'`
      (papel `admin`, oculto das listas de pessoas) com sessão `support_session_id`; limites, plano e estado do tenant não
      existem nesse host; teste em `support_test.go`
- [x] T055 [US2] Em `internal/audit/audit.go`, `internal/audit/query.go` e `internal/api/audit_handlers.go`: toda ação em
      > Feito em 2026-10-21: a auditoria grava `via_support` e o e-mail; a API do tenant mostra `viaSupport`/`supportName` e esconde o e-mail; testes em `audit_test.go` e no servidor real.
      sessão de suporte grava `via_support=1` e o e-mail, e a API mostra `viaSupport` e `supportName` ("Suporte da
      plataforma"); a gravação de auditoria nunca expõe apagar; teste em `audit_support_test.go`
- [x] T056 [P] [US2] Em `internal/platform/audit.go`: escritor de `platform_audit` usado por **todos** os handlers de super
      admin (FR-004), com quem, quando, o quê e o `reason`; as ações em sessão de suporte gravam nas duas auditorias
- [x] T057 [P] [US2] Em `web/src/central/` (CentralApp, CentralLoginPage, CentralSuperAdminsPage, `api.ts`; a SPA da central é carregada só no host dela),
      `web/src/api/central.ts`, `web/src/router.ts` e os catálogos `web/src/i18n/pt-BR.json` e `en-US.json`: casca da
      central (carregada só no host da central), login e a página de super admins mostrando a origem (fixo ou cadastrado);
      teste vitest da página
- [x] T058 [P] [US2] Test: `tests/e2e/central_access.spec.ts`: super admin entra e vê a central; admin de tenant não;
      subdomínio inexistente mostra a página neutra; super admin fixo não é removível pela tela

**Checkpoint**: a central existe, é restrita, e os hosts dos tenants são resolvidos e isolados. Ainda não há como criar
tenants (US1).

---

## Phase 5: User Story 1 - Super admin cadastra e administra tenants (Priority: P1)

**Goal**: criar, editar, suspender, reativar, renomear e remover tenants; definir os admins; primeiro acesso por convite.

**Independent Test**: Cenários 2 (passos 3 a 6) e 7 do quickstart: criar `acme`, abrir o convite no subdomínio, cadastrar o
login; suspender (apps parados, "Ambiente suspenso") e reativar; renomear (alias e aviso); remover (resumo, retenção e
cancelamento).

### Tests (devem falhar antes da implementação)

- [ ] T059 [P] [US1] Test: `tests/integration/tenant_lifecycle_test.go` (Cenário 7): criação idempotente e retomável após
      falha, convite de uso único (usado, expirado, reenviado e revogado deixam de valer), suspensão completa (portal, API,
      fila, ambientes, apps no destino falso, gateway), reativação, renomeação com `308` em `GET`, webhook aceito no alias
      com aviso, remoção com `removing`/`cancel-removal`/remoção definitiva que não toca os recursos externos (FR-008a)

### Implementation

- [x] T060 [US1] Em `internal/platformdb/migrations/0003_invites.sql` (inclui a coluna `tenants.apps_stopped`): `tenant_invites(id PK, tenant_id, email,
      token_hash UNIQUE, expires_at, used_at, revoked_at, created_by, created_at)`
- [x] T061 [P] [US1] Em `internal/platform/slugs.go` e `slugs_test.go`: validação do slug "3 a 40 caracteres, `[a-z0-9-]`,
      começa e termina com letra ou dígito, fora da lista reservada (`www`, `admin`, `api`, `central`, o host da central),
      livre e fora de `slug_reservations`", com os erros `tenant.slug_invalid`, `tenant.slug_taken`,
      `tenant.slug_reserved`
- [x] T062 [US1] Em `internal/platform/tenants.go`: `Tenants` (`Create`, `Get`, `List`, `Update`) com a criação como
      sequência de passos com estado e retomada: registro em `provisioning`, pasta e `tenant.db` migrado, receita padrão
      semeada com `defaultrecipe.Seeder`, host `primary`, admins, convites, estado `active`; dados da empresa em `company`
      (razão social, documento, contato, observações); erro `tenant.admin_required` sem admin
- [x] T063 [US1] Em `internal/platform/invites.go` e `internal/auth/bootstrap.go`: convite com o hash do token, validade de
      72 h (`platform_settings.invite_hours`), uso único e reenvio que revoga o anterior; abrir o link no host do tenant cria
      uma sessão `scope='bootstrap'` que só alcança o cadastro do provedor de login do tenant e deixa de valer ao usar, ao
      expirar, ao reenviar ou quando o login do tenant ficar ativo; teste em `invites_test.go`
- [x] T064 [US1] Em `internal/platform/tenant_admins.go`: `SetAdmins(ctx, tenantID, emails)` grava os admins no banco do
      tenant (papel `admin`), recusa lista vazia (`tenant.admin_required`) e audita a troca
- [x] T065 [P] [US1] Em `internal/providers/types.go`: acrescentar `Stop bool` a `PublisherCapabilities` e `Stop(ctx, app)`
      e `Start(ctx, app)` ao `Publisher` (idempotentes; contrato em `contracts/internal-interfaces.md` §6); os adaptadores
      sem a capacidade devolvem `Stop=false`; atualizar `docs/providers.md`
- [x] T066 [US1] Em `internal/providers/publisher/coolify/coolify.go`: implementar `Stop` e `Start` com os caminhos
      confirmados em T002 e `Capabilities().Stop = true`; falha de rede vira `provider.unreachable`
- [x] T067 [P] [US1] Test: `tests/contract/coolify_stop_test.go` com o servidor falso de `coolify_mgmt_test.go`: parar e
      iniciar, repetição sem efeito, indisponibilidade → `provider.unreachable`, destino sem a capacidade
- [x] T068 [US1] Em `internal/platform/lifecycle.go`: `Suspend` e `Reactivate` como passos com estado e retomada: (1) estado
      `suspended` e invalidação do cache de hosts, (2) `jobs.CancelTenant`, (3) desligar os ambientes ligados pela fila
      (`ClassStop`), (4) marcar os apps do tenant como `Suspended` no snapshot do gateway (inclusive públicos), (5) parar os
      apps nos destinos com `Publisher.Stop`; a reativação religa os apps (`Start`) e **não** religa os ambientes de edição
- [ ] T069 [US1] Em `internal/platform/suspend_job.go` e `cmd/averitor/main.go`: tarefa global `suspensao-apps` que repete a
      parada no destino até confirmar (destino fora do ar não impede o bloqueio do gateway) e registra em `job_runs`
- [x] T070 [US1] Em `internal/platform/rename.go`: renomear o slug cria o host `alias` com `expires_at` (30 dias,
      `platform_settings.alias_days`), reserva o slug antigo, redireciona `GET`/`HEAD` do alias com `308`, **aceita** requisições
      com corpo (webhooks) no alias atribuindo ao mesmo tenant com aviso registrado, encerra as sessões do tenant e alerta o
      admin para atualizar o login e os webhooks; recusa slug dentro do prazo de reserva
- [x] T071 [US1] Em `internal/platform/removal.go`: `RemovalSummary` (repositórios, apps publicados e conexões consultados no
      banco do tenant), `Remove` com confirmação digitando o slug (`tenant.confirm_mismatch`) que leva a `removing` com
      `removal_due_at` (30 dias, `platform_settings.tenant_removal_days`), `CancelRemoval` (volta a `suspended`) e a tarefa
      global que, vencido o prazo, apaga `tenants/<id>/`, os diretórios dos apps dele e o resumo, deixando só a linha de
      `tenants`, **sem tocar** em recursos externos (FR-008a)
- [x] T072 [US1] Em `internal/api/tenantstate.go`: middleware que responde `403 tenant.suspended` em toda rota do tenant
      suspenso, exceto `GET /api/v1/me`; o portal carrega a SPA de "Ambiente suspenso" para quem tem conta, e quem não tem vê
      a página neutra
- [x] T073 [US1] Em `internal/api/central_tenants_handlers.go`: `GET/POST /central/tenants`, `GET/PATCH
      /central/tenants/{id}`, `PUT /central/tenants/{id}/admins`, `POST/DELETE …/invites`, `POST …/suspend`, `…/reactivate`,
      `…/rename`, `GET …/removal-summary`, `POST …/remove` e `…/cancel-removal` com os erros do contrato
      (`tenant.state_invalid`, `tenant.confirm_mismatch`, …), `reason` obrigatório nas ações destrutivas e auditoria na
      central
- [x] T074 [P] [US1] Em `internal/api/central_audit_handlers.go`: `GET /central/audit?tenant=&actor=&action=&from=&to=&page=`
      sobre `platform_audit`
- [x] T075 [P] [US1] Em `web/src/central/CentralTenantsPage.ts`, `CentralTenantPage.ts` e `web/src/pages/SuspendedPage.ts`: lista com
      filtros, criação (nome, slug, dados da empresa, plano, admins e convites), detalhe (admins, convites, hosts, estado) e as
      ações suspender, reativar, renomear e remover com motivo e confirmação por slug e o resumo dos recursos externos; a
      `SuspendedPage` mostra "Ambiente suspenso"; textos em `pt-BR.json` e `en-US.json`; testes vitest
- [x] T076 [P] [US1] Em `web/src/pages/CentralAuditPage.ts` e `web/src/api/central.ts`: página da auditoria da central
- [x] T077 [P] [US1] Test: `tests/e2e/central_tenants.spec.ts`: criar tenant, abrir o convite no subdomínio, cadastrar o
      login, suspender e ver "Ambiente suspenso", reativar, renomear e remover

**Checkpoint**: é possível atender uma segunda empresa. US8, US2 e US1 (todo o P1) entregues.

---

## Phase 6: User Story 4 - Tela de operação global (Priority: P2)

**Goal**: a central lista os ambientes de todos os tenants e a situação do servidor; o card do servidor sai da operação do
tenant.

**Independent Test**: Cenário 5 (passos 1, 2 e 5) do quickstart: ambientes ligados em dois tenants aparecem na central com
filtro e ordenação; a operação de um tenant mostra só os dele e não tem o card do servidor; a tela abre em até 3 s com 500
apps e 20 ambientes ligados.

### Tests (devem falhar antes da implementação)

- [x] T078 [P] [US4] Test: `internal/api/platform_ops_test.go`: `/platform/environments` com filtro por tenant e ordenação
      por memória, CPU e disco; `/platform/server`; no multi-tenant a operação do tenant não traz o bloco do servidor

### Implementation

- [ ] T079 [US4] Em `internal/platformdb/migrations/0005_ops.sql`: `running_envs(app_id PK, tenant_id, app_name, state,
      mem_bytes, cpu_millis, disk_bytes, mem_limit_bytes, cpu_limit_millis, disk_limit_bytes, sampled_at, stop_reason)` e
      `server_samples(at, mem_total, mem_used, disk_total, disk_used, cpu_millis)`
- [ ] T080 [US4] Em `internal/metrics/collector.go` e `host.go`: o coletor passa a gravar as amostras do servidor em
      `server_samples` (retenção de 7 dias) e o resumo de cada ambiente ligado em `running_envs` (tarefa global
      `metricas`, que percorre os tenants), mantendo as amostras por ambiente no banco do tenant
- [ ] T081 [US4] (parcial: `internal/api/platform_ops_handlers.go` já serve `/platform/server`, `/platform/environments` e `…/stop` agregando os tenants, ainda sem `running_envs` nem histórico e sem ligar ao `main.go`) Em `internal/api/platform_ops_handlers.go`: `GET /platform/server` (memória, disco, CPU, histórico de 7
      dias, `protectPercent`), `GET /platform/environments?tenant=&sort=&order=` lendo `running_envs` com cache de 5 s, e
      `POST /platform/environments/{appId}/stop` com `reason` obrigatório que desliga de forma ordenada pela fila, grava nas
      duas auditorias ("Suporte da plataforma") e abre o alerta ao admin do tenant (FR-021a)
- [ ] T082 [US4] Em `internal/api/operations_handlers.go`: no multi-tenant a operação do tenant **remove** o bloco `server`
      e lista só os ambientes do tenant; no standalone o bloco do servidor passa a vir de `/platform/server`
- [ ] T083 [US4] Em `web/src/pages/PlatformOperationsPage.ts` e `web/src/pages/OperationsPage.ts`: nova página com a lista
      global (tenant, app, estado, memória, CPU, disco, filtro e ordenação), o card do servidor com histórico e o botão de
      desligar com motivo; a `OperationsPage` perde o card do servidor no multi-tenant; textos em `pt-BR.json` e
      `en-US.json`; testes vitest
- [ ] T084 [P] [US4] Test: `tests/integration/ops_perf_test.go`: 500 apps e 20 ambientes ligados em vários tenants; a lista
      global responde em até 3 s e a amostra do servidor se atualiza em até 1 min (SC-005)
- [ ] T085 [P] [US4] Test: `tests/e2e/platform_operations.spec.ts`: lista global, filtro, ordenação, desligar com motivo e
      a operação do tenant sem o card do servidor

**Checkpoint**: o super admin enxerga o servidor compartilhado.

---

## Phase 7: User Story 5 - Fila global de processos (Priority: P2)

**Goal**: uma única fila global, justa entre tenants, visível só na central.

**Independent Test**: Cenário 5 (passos 3 e 4) do quickstart: 20 pedidos em um tenant e 1 em outro; o do segundo é atendido
na vaga seguinte; a central mostra a fila com o tenant; a operação do tenant não tem o card de filas.

### Tests (devem falhar antes da implementação)

- [ ] T086 [P] [US5] Test: `internal/jobs/queue_fair_test.go`: com 20 pedidos de um tenant e 1 de outro, o do segundo é o
      segundo a ser atendido (SC-004); limites por classe continuam globais; `CancelQueued` só atinge pedido em espera

### Implementation

- [ ] T087 [US5] Em `internal/jobs/queue.go`: por classe, uma lista de espera por tenant atendida em **rodízio** (ponteiro
      de rodada) em vez de uma fila única; sem tenant (`""`) há uma lista só; a posição que o usuário vê é a do pedido dentro
      do tenant na roda (contrato em `contracts/internal-interfaces.md` §4)
- [ ] T088 [US5] Em `internal/api/platform_queue_handlers.go`: `GET /platform/queue` (classes, limites e trabalhos com
      tenant, classe, chave, estado e posição) e `DELETE /platform/queue/{jobId}` com `reason`, só para pedidos `queued`,
      auditado nas duas auditorias
- [ ] T089 [US5] Em `internal/api/operations_handlers.go` e `internal/api/router.go`: no multi-tenant, remover `GET
      /api/v1/queue` (`404`) e o card de filas da operação do tenant; manter o `activity` por app com a posição do próprio
      pedido; no standalone a fila continua no portal do admin via `/platform/queue`
- [ ] T090 [P] [US5] Em `web/src/pages/PlatformOperationsPage.ts` e `web/src/pages/OperationsPage.ts`: card da fila global
      na central (com o tenant de cada pedido e o cancelamento com motivo) e retirada do card de filas da operação do
      tenant; textos nos catálogos; testes vitest
- [ ] T091 [P] [US5] Test: `tests/integration/queue_suspend_test.go`: suspender um tenant com pedidos pendentes os cancela e
      os de outros tenants seguem

**Checkpoint**: a fila é global e justa.

---

## Phase 8: User Story 3 - Limites globais e planos por tenant (Priority: P2)

**Goal**: planos e limites globais por tenant, aplicados na criação e na ligação, com proteção do servidor e limite rígido
de 98% do ambiente.

**Independent Test**: Cenário 4 do quickstart: máximo de 2 ambientes ligados recusa o 3º com a mensagem do limite; cinco
pedidos simultâneos contra o limite de 2 aceitam exatamente 2; reduzir o limite não desliga nada; servidor acima de 90%
recusa novas ligações; um ambiente a 98% é encerrado de forma ordenada e não religa sozinho.

### Tests (devem falhar antes da implementação)

- [ ] T092 [P] [US3] Test: `internal/tenantlimits/guard_test.go`: limites de ligados, criados, memória, CPU e disco; combinação
      com o limite da receita pelo mais restritivo; 5 admissões simultâneas contra o limite de 2 aceitam exatamente 2 (FR-016,
      SC-003); redução do limite abaixo do uso não desliga nada e marca `over_limit`; recusa por `server.capacity` sem fila
- [ ] T093 [P] [US3] Test: `internal/tenantlimits/watchdog_test.go`: 98% da memória por 2 amostras seguidas e 98% do disco
      pedem o desligamento ordenado, gravam `stop_reason`, impedem a religação automática e geram o alerta (FR-020a, FR-020b)

### Implementation

- [ ] T094 [US3] Em `internal/platformdb/migrations/0006_plans.sql`: `plans(id PK, name UNIQUE, memory_mb, cpus, disk_mb,
      max_running, max_created, ai_quota_tokens, ai_quota_cost_micros, archived_at)` (valores `NULL` = sem limite; plano
      arquivado não aceita novos tenants)
- [ ] T095 [US3] Em `internal/platform/plans.go`: CRUD de planos (`plan.name_taken`, `plan.in_use` ao arquivar sem destino),
      `tenant_limits.overrides`, e `Effective(tenantID)` = `plano ⊕ ajustes` (ajustes ganham) com cache e invalidação; sem plano
      valem os limites padrão da instalação em `platform_settings.default_limits`; teste em `plans_test.go`
- [ ] T096 [US3] Em `internal/tenantlimits/guard.go`: `Guard` com `AdmitCreate`, `AdmitStart` e `Usage`; contagem (premissa do
      spec): memória e CPU somam o que as receitas reservam dos ambientes **ligados** (`recipes.Resources`), ligados =
      `starting`/`running`, criados = apps do tenant, disco = última medição de cada app do tenant (ligado ou não);
      mutex por tenant e reservas em memória (5 min, reconciliadas a cada minuto) contra a corrida; erro
      `tenant.limit_exceeded` com `limit`, `current`, `max`
- [ ] T097 [US3] Em `internal/apps/service.go` e `internal/workspaces/service.go`: chamar `Guard.AdmitCreate` antes de criar o
      app e `Guard.AdmitStart` antes de enfileirar a ligação, liberando a reserva quando o ambiente chega a `running` ou
      falha; mensagens pelo catálogo de idiomas
- [ ] T098 [US3] Em `internal/tenantlimits/server.go`: `AdmitServer` usa a última amostra de memória e disco do servidor e
      recusa ligações e criações de **qualquer** tenant acima de `SERVER_PROTECT_PERCENT` (padrão 90, editável em
      `platform_settings`) com `server.capacity`, sem fila e sem desligar nada, e abre o alerta `server_capacity` na central
- [ ] T099 [US3] Em `internal/tenantlimits/watchdog.go` e `internal/runtime/docker/client.go`: leitura rápida da memória de
      cada ambiente ligado (estatística de contêiner, uma leitura por ambiente) a cada 10 s e o limite rígido: 98% da memória
      por 2 amostras, ou 98% do disco na medição de disco, pede o desligamento ordenado pela fila (`ClassStop`, com a rotina
      de salvar do TTL), grava `workspaces.stop_reason`/`stopped_at`, abre o alerta `workspace_hard_limit` ao admin do tenant
      e impede a retomada automática (a próxima ligação manual mostra o aviso)
- [ ] T100 [US3] Em `internal/tenantlimits/alerts.go`: tarefa `limites-tenant` (1 min) que alerta o admin do tenant e a
      central a 80% e a 100% de qualquer limite uma vez por faixa (`tenant_limit_80`, `tenant_limit_100`), e o aviso de
      sobrealocação (`limits_overcommit`) ao salvar um limite e a cada hora quando a soma dos limites passa da capacidade do
      servidor, sem bloquear o salvamento (FR-020)
- [ ] T101 [US3] Em `internal/api/central_plans_handlers.go` e `internal/api/usage_handlers.go`: `GET/POST /central/plans`,
      `PATCH /central/plans/{id}`, `POST …/archive`, `PUT /central/tenants/{id}/limits` (devolve limites efetivos,
      `overLimit` e `overcommit`), `GET/PATCH /platform/limits` (standalone, opcionais) e `GET /api/v1/usage` somente leitura
      para o admin do tenant
- [ ] T102 [P] [US3] Em `web/src/components/workspace-state.ts` e `web/src/pages/EditorFramePage.ts`: o editor mostra "limite
      de memória (ou disco) atingido, avise o administrador" quando o ambiente foi encerrado pelo limite rígido; textos nos
      catálogos
- [ ] T103 [P] [US3] Em `web/src/pages/CentralPlansPage.ts`, a seção de limites em `CentralTenantPage.ts` e
      `web/src/pages/UsagePage.ts`: planos, limites e ajustes por tenant com o aviso de sobrealocação, e a página de consumo
      do tenant, somente leitura; textos nos catálogos; testes vitest
- [ ] T104 [P] [US3] Test: `tests/e2e/limits.spec.ts`: recusa do 3º ambiente ligado, mensagem do limite, redução do limite
      sem desligar nada e a página de consumo do tenant

**Checkpoint**: o servidor compartilhado fica protegido e a cobrança tem base.

---

## Phase 9: User Story 7 - Proxy de IA geral (Priority: P2)

**Goal**: todo tráfego de IA dos ambientes passa pelo proxy; a chave real nunca entra no ambiente; consumo medido por app e
pessoa, com relatórios, cota do plano para o modelo da plataforma e tetos do tenant.

**Independent Test**: Cenário 6 do quickstart: com um modelo da plataforma e uma chave própria, nenhuma chave real aparece
no ambiente; o relatório separa o consumo por app e pessoa e bate com o provedor falso; a 100% da cota nenhuma chamada
chega ao provedor.

### Tests (devem falhar antes da implementação)

- [ ] T105 [P] [US7] Test: `tests/contract/aiproxy_test.go` com provedor falso em memória: streaming com e sem `usage`
      (estimativa marcada), atribuição por app e pessoa, cota a 80% e 100%, teto do tenant, credencial revogada, tenant
      suspenso, chave da plataforma sem segredo visível, provedor fora do ar, e a soma dos eventos igual aos totais do
      provedor falso (SC-007)
- [x] T106 [P] [US7] Test: `tests/integration/ai_no_real_key_test.go`: varredura do sistema de arquivos do ambiente, das
      variáveis de ambiente e da configuração do agente não encontra a chave real; o agente aponta para
      `http://averitor-ai:8090/v1` (SC-008)

### Implementation

- [ ] T107 [US7] (parcial: `0025_ai_proxy.sql` traz só `ai_credentials` e `ai_usage_events` (com `streamed` e `error`); as mudanças em `ai_keys` e `ai_caps` ficam para o multi-tenant) Em `internal/db/migrations/0025_ai_proxy.sql` (tenant): `ai_keys` ganha `origin TEXT NOT NULL DEFAULT
      'own' CHECK (origin IN ('own','platform'))` e `platform_key_id TEXT`, e `api_key_enc` passa a aceitar vazio para
      `origin='platform'`; novas `ai_credentials(token_hash PK, app_id, workspace_id, ai_key_id, created_at, expires_at,
      revoked_at)`, `ai_usage_events(id PK, at, app_id, user_id NULL, ai_key_id, model, tokens_in, tokens_out,
      tokens_cached, cost_micros, estimated, status, latency_ms)` com índices por `at` e por (`app_id`, `at`), e
      `ai_caps(id PK, scope CHECK IN ('total','key','app'), ref_id, cost_micros_limit, action CHECK IN
      ('alert','block'), period_key, notified_80_at, notified_100_at)`; teste de migração no padrão existente
- [ ] T108 [US7] Em `internal/platformdb/migrations/0007_ai_platform.sql`: `ai_platform_keys(id PK, name UNIQUE, base_url,
      model, context_window, supports_images, preços de entrada, saída e cache por milhão, supports_prompt_cache,
      secret_enc BLOB, created_at)`, `ai_platform_grants(tenant_id, key_id, granted_at, revoked_at, PK(tenant_id,
      key_id))` e `ai_usage_monthly(tenant_id, month 'YYYY-MM', origin CHECK IN ('platform','tenant'), key_id, tokens_in,
      tokens_out, tokens_cached, cost_micros, calls, estimated_calls, PK(tenant_id, month, origin, key_id))`
- [ ] T109 [US7] Em `internal/aikeys/aikeys.go`: chave `origin='platform'` (linha-espelho sem segredo criada na concessão,
      `Resolve` busca o segredo em `ai_platform_keys`), `IssueCredential(ctx, orgID, app, workspaceID)` que devolve
      `(baseURL, credential)` sem o segredo (formato `avt_<12 hex do tenant>_<32 bytes aleatórios em base64url>`, só o hash
      SHA-256 em `ai_credentials`), `RevokeCredentials` ao desligar o ambiente, revogar a chave ou revogar o modelo da
      plataforma; revogar um modelo avisa o admin do tenant (FR-038); teste em `aikeys_test.go`
- [ ] T110 [US7] (parcial, feito em `internal/aiproxy/server.go`: credencial, repasse, troca de chave, atribuição à pessoa, 8 chamadas por ambiente, 20 MB, corte de 120 s, rotas e Azure; falta o teto/cota e a recusa de endereços internos da chave da plataforma) Em `internal/aiproxy/server.go`: listener em `AI_PROXY_ADDR`, autenticação da credencial (cache de 30 s),
      verificações na ordem de `contracts/ai-proxy.md` (credencial → tenant `active` → chave do app → teto → cota), repasse
      ao endereço da chave com a troca do cabeçalho (Bearer ou `api-key` no Azure) sem cabeçalhos do ambiente, atribuição à
      pessoa pelo detentor atual (`workspaces.Lock.Current`, cache de 10 s), 8 chamadas simultâneas por ambiente, corpo
      máximo de 20 MB, corte por inatividade de 120 s, recusa de endereços internos para chave da plataforma (resultado de
      T005) e rotas de T003; erros no formato da OpenAI com mensagem do catálogo de idiomas
- [x] T111 [US7] Em `internal/aiproxy/meter.go` e `meter_test.go`: leitura de `usage` em JSON, em SSE de `chat/completions`
      com `stream_options.include_usage=true` injetado e nos eventos `response.completed`, estimativa por caracteres ÷ 4
      marcada `estimated=1` quando o provedor não informa, e custo em micro-unidades pelos preços da chave; erro do provedor
      não cobra
- [ ] T112 [US7] Em `internal/aiproxy/quota.go` e `quota_test.go`: cota mensal do plano **só** para `origin='platform'`
      (tokens e custo; mês de calendário no fuso da instalação; mudar de plano vale na hora sem zerar), teto do tenant
      (`ai_caps`) para qualquer chave, alertas a 80% e 100% por faixa ao tenant e à central, e ampliação de cota pelo super
      admin
- [x] T113 [US7] (feito em `internal/aiproxy/events.go`: lote a cada 2 s e retenção de 12 meses; o contador mensal da plataforma fica para o multi-tenant) Em `internal/aiproxy/events.go`: gravação em lote (a cada 2 s) de `ai_usage_events` no banco do tenant e
      soma no contador do mês gravado em `ai_usage_monthly` a cada 10 s; retenção de 12 meses
      (`platform_settings.ai_usage_retention_months`) na tarefa de retenção
- [x] T114 [US7] (atrás de `AI_PROXY`; a credencial vai em `/run/averitor/ai-key` e o `baseURL` aponta ao proxy) Em `internal/workspaces/agent_start.go`, `internal/workspaces/service.go` e
      `internal/workspaces/agentcfg.go`: no lugar de entregar a chave real, gravar a credencial em `/run/averitor/ai-key` e
      apontar o `baseURL` do agente para o proxy; revogar a credencial ao desligar; a verificação de compatibilidade do admin
      em `internal/api/recipes_check_handlers.go` continua chamando o provedor direto
- [x] T115 [US7] Em `internal/runtime/docker/client.go`: `connectSelf` conecta o Averitor à rede do ambiente com o apelido
      `averitor-ai`; a rede de um ambiente continua sem alcançar a de outro
- [ ] T116 [US7] Em `internal/aiproxy/legacy.go`: na atualização, listar os ambientes já ligados com a chave real antiga
      (alerta `legacy_ai_key` ao admin do tenant e `legacy_ai_keys` na central), que some quando não restar nenhum (sem
      reiniciar à força, princípio VI)
- [ ] T117 [US7] Em `internal/api/ai_handlers.go`: `GET/POST/PATCH/DELETE /platform/ai/models`, `PUT
      /platform/ai/models/{id}/grants`, `GET /platform/ai/usage` e `…/export` (CSV), e do tenant `GET/PUT /api/v1/ai/caps`,
      `GET /api/v1/ai/usage` e `…/export`; o segredo nunca é devolvido; as chaves da plataforma aparecem em `GET
      /api/v1/ai/keys` com `origin:"platform"` e sem edição
- [ ] T118 [US7] Em `internal/aiproxy/health.go`: sonda de saúde do proxy; quando cai, alerta `ai_proxy_down` na central e
      mensagem clara de IA indisponível no ambiente (FR-039), sem perder o trabalho do usuário
- [ ] T119 [P] [US7] (parcial: `web/src/pages/AIUsagePage.ts` com o relatório por app/pessoa/chave/modelo/dia, falhas e CSV; faltam modelos da plataforma e tetos) Em `web/src/pages/PlatformAIPage.ts` e `web/src/pages/AIKeysPage.ts`: modelos da plataforma e
      concessões (central), origem da chave, tetos e relatório de consumo por app, pessoa, chave, modelo e período com
      exportação no tenant; textos nos catálogos; testes vitest
- [ ] T120 [P] [US7] (parcial: `tests/e2e/ai_usage.spec.ts` cobre o relatório; faltam alerta a 80% e bloqueio a 100%) Test: `tests/e2e/ai_usage.spec.ts`: consumo por app no relatório, alerta a 80%, bloqueio a 100% e
      chave da plataforma sem segredo visível

**Checkpoint**: o custo de IA por app é mensurável e a chave real está protegida.

---

## Phase 10: User Story 6 - Dados segregados por tenant (Priority: P2)

**Goal**: backup, exportação e remoção por tenant sem tocar nos outros; falhas isoladas; webhooks, logs e tarefas
atribuídos ao tenant certo.

**Independent Test**: Cenário 8 (passos 2 e 3) e Cenário 7 (passos 4 e 5) do quickstart: backup de um tenant não altera o
outro; exportar `acme` gera pacote sem segredos; falha de migração ou de tarefa em um tenant não afeta os demais.

### Tests (devem falhar antes da implementação)

- [ ] T121 [P] [US6] Test: `tests/integration/tenant_backup_test.go`: backup de um tenant contém só os dados dele, remover
      outro tenant não o altera, restaurar em outra pasta devolve só os dados daquele tenant, e a restauração em instalação
      com outra chave mestra avisa que os segredos precisam ser recadastrados (SC-006)
- [x] T122 [P] [US6] Test: `internal/tenantexport/secrets_test.go` (`TestInventoryCoversEncryptedColumns`): lê o esquema
      migrado e falha se existir coluna `*_enc` fora do inventário de T038

### Implementation

- [ ] T123 [US6] Em `internal/backups/backups.go`: o backup diário passa a incluir uma cópia consistente do `tenant.db` por
      tenant (`VACUUM INTO`, sem parar o tenant) além do que já salva dos apps, com retenção e alerta como os atuais
- [x] T124 [US6] Em `internal/tenantexport/export.go`: `Export(ctx, pool, tenantID, w)` gera o `.tar.gz` com
      `manifest.json` (versão do formato, versão do esquema, tenant, inventário de segredos, SHA-256) e `tenant.db` com as
      colunas cifradas **zeradas**; os arquivos de trabalho dos ambientes não vão no pacote; teste em `export_test.go`
- [x] T125 [US6] Em `internal/tenantexport/import.go` e `cmd/averitor/import.go`: `Import` e o comando `averitor tenant
      import <arquivo>` só aceitam instalação standalone nova e vazia (recusam se houver apps, pessoas ou receitas além das de
      fábrica), validam versão e hash, criam o tenant, rodam as migrações pendentes e devolvem a lista de segredos a
      recadastrar; pacote corrompido ou de versão incompatível é recusado sem alterar nada
- [ ] T126 [US6] Em `internal/api/central_export_handlers.go`: `POST /central/tenants/{id}/export` (trabalho em segundo
      plano), `GET /central/exports/{jobId}` e `…/download`, com `tenant.export_failed`; auditoria na central
- [ ] T127 [US6] Em `internal/platform/migrate.go`: a falha de migração de um tenant o marca `migration_failed`, alerta a
      > Feito em 2026-10-21: parcial: a falha de migração marca `migration_failed` e mantém os demais no ar (`platform.bootMulti`, testado). Faltam o alerta `migration_failed` na central e refazer a migração por um comando.
      central (`migration_failed`), mantém os demais no ar e permite refazer a migração; teste em `migrate_test.go`
- [x] T128 [US6] Em `cmd/averitor/main.go`: registrar com `RegisterPerTenant` as tarefas por tenant (`sincronizar-acesso`,
      > Feito em 2026-10-21: as tarefas por tenant rodam com `RegisterPerTenant` e gravam `job_runs`; `GET /api/v1/central/jobs` existe. A tela é a T132; `metricas` e `imagens-ambiente` seguem por tenant (não globais) por enquanto.
      `saude-acesso-apps`, `janelas-e-ttl`, `disco`, `chave-ia`, `varredura-diaria`, `retencao-auditoria`, `backup-diario`,
      `sincronizar-areas`, `sessoes-expiradas`) e manter as globais (`metricas`, `imagens-ambiente`, `limites-tenant`,
      `reservas`, retenções da plataforma, `suspensao-apps`, remoção de tenants vencidos); `internal/api/central_jobs_handlers.go`
      expõe `GET /central/jobs` com o estado da última execução por tenant (FR-044)
- [ ] T129 [US6] Em `internal/api/hooks_handlers.go` e nos retornos de login: webhooks de Git, ganchos de publicação e
      > Feito em 2026-10-21: parcial: webhooks, retornos de login e ganchos são atribuídos ao tenant pelo host, os endereços gerados usam o host do tenant e tenant suspenso responde 403; falta o teste `hooks_tenant_test.go` e o registro da chamada rejeitada.
      retornos de login são atribuídos ao tenant pelo host; chamada para tenant inexistente, suspenso, removido ou diferente
      do esperado é rejeitada sem alterar dados e registrada (FR-043, SC-018); os endereços gerados no provisionamento usam o
      host do tenant; teste em `hooks_tenant_test.go`
- [ ] T130 [P] [US6] Em `internal/logging/` e `internal/alerts/alerts.go`: logs, métricas, alertas e auditoria identificam o
      tenant; o admin do tenant só vê os do próprio tenant e a central vê todos (FR-045); teste de que um log não traz segredo
- [ ] T131 [P] [US6] Test: `tests/integration/env_isolation_test.go`: com ambientes de dois tenants ligados, de um não se
      alcança a rede, o disco nem os dados do outro nem da plataforma (FR-028a, SC-017); se a rede por ambiente não bastar,
      ajustar `internal/runtime/docker/client.go` e registrar em `deploy/README.md`
- [ ] T132 [P] [US6] Em `web/src/pages/CentralJobsPage.ts` e o botão de exportar em `CentralTenantPage.ts`: estado das
      tarefas por tenant e exportação com download; textos nos catálogos; testes vitest

**Checkpoint**: cada tenant pode ser salvo, exportado e removido sozinho.

---

## Phase 11: User Story 8 (continuação) - Conversão e importação (Priority: P1)

**Goal**: converter uma instalação standalone para multi-tenant, migrar um tenant para uma instalação standalone dedicada e
**importar instalações standalone existentes como tenants** de um multi-tenant.

**Independent Test**: Cenário 8 (passos 3 e 4) e Cenário 10 do quickstart: converter preserva 100% dos dados e deixa só quem
executou e a lista fixa como super admins; a importação em instalação nova recria o tenant sem segredos; importar uma
instalação existente preserva dados, segredos (com a chave da origem) e pastas de trabalho e deixa a origem intacta.

**Dependências**: precisa de US2 (central e hosts), US1 (tenants) e US6 (exportação e importação); T138 usa o inventário de
T038 e a criação de tenant de T062.

- [x] T133 [P] [US8] Test: `tests/integration/convert_test.go`: converter uma instalação standalone com dados (domínio da
      central, slug do tenant, login da central) preserva 100% dos dados por comparação antes e depois (SC-015); só quem
      executou a conversão e a lista fixa são super admins e os demais admins seguem como admins do tenant sem operação global;
      interromper no meio volta ao standalone sem perda; slug inválido ou login da central sem teste bem-sucedido recusa antes
      de alterar qualquer coisa
- [x] T134 [US8] (feito em `internal/platform/convert.go` e `cmd/averitor/convert_cmd.go`; só `--dry-run` até `platform.MultiTenantSupported` virar verdadeiro) Em `internal/platform/convert.go` e `cmd/convert.go`: `Convert` atômico sobre a `platform.db`: validar o
      novo layout, copiar o `tenant.db` como segurança, gravar `install_meta.mode='multi-tenant'`, o host
      `<slug>.<TENANT_DOMAIN>` do tenant existente e o super admin (quem executou mais a lista fixa), invalidar as sessões e
      avisar que os endereços de retorno do login precisam ser atualizados; comando `averitor convert-to-multi-tenant --slug
      <slug> --login-provider <arquivo>`; a conversão inversa não existe
- [ ] T135 [P] [US8] Em `web/src/pages/ConvertPage.ts`: assistente no portal do admin (domínio da central, slug, login da
      central com teste, resumo do que muda e confirmação) que chama a mesma lógica; textos nos catálogos; teste vitest
- [ ] T136 [P] [US8] Test: `tests/e2e/convert.spec.ts`: o assistente converte uma instalação de teste e o admin passa a
      usar a central e o subdomínio

### Importação de instalações standalone existentes como tenants (FR-041i, SC-020)

**Goal**: juntar várias instalações standalone numa só multi-tenant, sem alterar as origens e sem recadastrar segredos.

**Independent Test**: Cenário 10 do quickstart.

- [x] T137 [P] [US8] Test: `tests/integration/import_installation_test.go` (Cenário 10), com duas origens montadas só para
      leitura e `SECRET_KEY` diferentes: dados idênticos por comparação de contagens (SC-020); segredos abertos com a chave da
      origem (0 recadastros) e, sem a chave, listados; pastas de trabalho com a mesma contagem de arquivos e tamanho por app;
      **hash do banco e das pastas da origem iguais antes e depois**; recusas sem alterar nada (slug em uso, id de app
      colidindo, ambiente da origem ligado, esquema da origem mais novo, pasta ilegível); interrupção em cada passo seguida
      de repetição sem duplicar o tenant; `DryRun` não grava
- [x] T138 [US8] Em `internal/tenantexport/installation.go`: `ImportInstallation` conforme `contracts/internal-interfaces.md`
      §8 e `research.md` R16: validar pré-condições sem gravar; abrir a origem com `mode=ro` e copiar o banco com `VACUUM INTO`
      para `tenants/<novoId>/tenant.db` do destino; migrar para o esquema atual; reselar os segredos do inventário
      (`internal/secrets/inventory.go`) abrindo com a chave mestra da origem e regravando com a chave do novo tenant **só em
      memória** (valor que não abre é zerado e vai para `ResecretNeeded`); criar o tenant pelo mesmo caminho de T062 (estado
      `provisioning` até concluir, retomável); a origem nunca é escrita
- [x] T139 [US8] Em `internal/tenantexport/workspaces.go`: copiar `workspaces/<appId>` (e `run/<appId>` quando existir) da
      origem para o destino preservando permissões e dono, conferir cada app por contagem de arquivos e soma de tamanhos, e
      corrigir `workspaces.data_path` quando a origem guardava caminho absoluto diferente; teste em `workspaces_test.go`
      (inclui arquivos sem commit, links simbólicos e arquivo ilegível)
- [x] T140 [US8] Em `internal/provisioning/resync.go`: reexecutar os passos idempotentes de provisionamento que (re)criam os
      webhooks de Git e os ganchos de publicação de cada app do tenant importado com o host do novo tenant, devolvendo os que
      falharam (`WebhooksPending`) sem interromper os demais; levantar antes, em `internal/provisioning` e `internal/pushes`,
      quais passos fazem isso e registrar em `research.md`; teste com os provedores falsos de `tests/contract`
- [x] T141 [US8] (feito em `cmd/averitor/tenant_cmd.go`: `import-installation`, `export`, `import`, `resync-webhooks`) Em `cmd/averitor/import_installation.go` e `cmd/averitor/export.go`: os comandos `averitor tenant
      import-installation --source-data <pasta> --slug <slug> [--source-secret-key-file <arquivo>] [--no-copy-workspaces]
      [--dry-run]` e `averitor tenant export --out <arquivo>` (pacote da instalação standalone, FR-041h); a chave mestra da
      origem é lida só de arquivo, nunca de argumento ou variável de ambiente, e nunca aparece em log; imprimir o relatório
      (contagens, segredos a recadastrar, webhooks pendentes, aviso do login com o novo subdomínio)
- [x] T142 [P] [US8] Em `deploy/README.md`: seção "Juntar várias instalações em uma só" com a ordem operacional de
      `research.md` R16 (atualizar as origens, subir o multi-tenant novo e vazio com os volumes das origens montados `:ro`,
      importar uma a uma, conferir o relatório, atualizar login e webhooks, cortar o tráfego, manter a origem parada por
      alguns dias), a ordem de atualização das instalações atuais (instância de teste primeiro, depois a de produção, com
      cópia do `/data` antes) e o **rollback** (parar, devolver `averitor.db.pre-004` para `averitor.db`, apagar
      `platform.db` e `tenants/`, voltar a imagem antiga)
- [ ] T143 [P] [US8] Em `internal/api/central_tenants_handlers.go` e `web/src/pages/CentralTenantPage.ts`: exibir, no tenant
      importado, o relatório da importação (segredos a recadastrar, webhooks pendentes e o aviso do login) até o admin
      concluir cada item; textos nos catálogos; teste vitest

**Checkpoint**: o crescimento do standalone para o serviço multi-tenant, a saída inversa por importação e a junção de
várias instalações existentes numa só estão cobertos.

---

## Phase 12: Polish e cross-cutting

**Purpose**: o que atravessa as histórias

- [ ] T144 [P] Em `internal/api/central_settings_handlers.go` e `web/src/pages/CentralSettingsPage.ts`: `GET/PUT
      /central/settings` para `platform_settings` (limiar de proteção do servidor, prazos de convite, alias, remoção, reserva
      de slug, tempos da sessão de suporte e retenções) com validação dos intervalos
- [ ] T145 [P] Em `internal/api/central_alerts_handlers.go` e `web/src/pages/CentralAlertsPage.ts`: `GET /central/alerts` e
      `POST /central/alerts/{id}/read` e a página dos alertas da central
- [ ] T146 Em `internal/platform/retention.go`: retenções da plataforma (auditoria da central 12 meses, `server_samples` 7
      dias, `platform_alerts`, consumo de IA 12 meses) em tarefa global; teste em `retention_test.go`
- [ ] T147 [P] Em `deploy/compose.coolify.yaml`, `deploy/compose.coolify.gateway.yaml` e `deploy/README.md`: `expose` de
      > Feito em 2026-10-21: parcial: `deploy/README.md` ganhou "Instalar em multi-tenant", e os composes repassam `AVERITOR_MODE`/`TENANT_DOMAIN`. Faltam o `expose` de `8090`, o backup por tenant e a recuperação do último super admin.
      `8090` (nunca `ports`), variáveis novas, multi-tenant exige o gateway e o curinga `*.<TENANT_DOMAIN>` (DNS e
      certificado), rede do proxy de IA, backup por tenant, conversão e importação, e a recuperação do último super admin
- [ ] T148 Em `tests/memory/rss_test.go` e `docs/release-checklist.md`: cenário multi-tenant com 50 tenants cadastrados e
      `TENANT_DB_OPEN=16`, sem ambientes ligados e com a carga máxima: pico abaixo de **512 MB**; medir o custo do
      `Watchdog` com 20 ambientes (alvo: menos de 1% de CPU) e o snapshot do gateway com 500 hosts; comparar com a linha de
      base de T004; ajustar `TENANT_DB_OPEN`, `cache_size` e o intervalo do `Watchdog` conforme medido e registrar
- [ ] T149 [P] Em `web/src/i18n/pt-BR.json`, `en-US.json` e os testes `tests/e2e/i18n_lint.spec.ts` e
      `tests/e2e/accessibility.spec.ts`: nenhum texto fora do catálogo nas telas novas e WCAG 2.1 AA nas páginas da central,
      de operação, de consumo e de suspensão
- [ ] T150 [P] Revisão de segurança do proxy e da central registrada em `research.md`: SSRF, cabeçalhos repassados,
      credencial (comparação em tempo constante, hash), tamanho de corpo, validação do `Host`, convites e tickets de uso
      único, cookies, **o tratamento da chave mestra da origem na importação de instalação (lida de arquivo, só em memória,
      fora de log e de argumentos de processo)**, e que nenhum segredo vai a log (OWASP Top 10, princípio V)
- [ ] T151 Executar o roteiro de [quickstart.md](quickstart.md) (Cenários 1 a 10) e registrar o resultado, a data e o que
      não pôde ser testado em `docs/release-checklist.md` (SC-007 contra a fatura real e SC-005 no porte de referência
      ficam registrados como medições)
- [ ] T152 Rodar a suíte inteira: `go build ./...`, `go vet ./...`, `go test ./...`, `go test ./tests/contract/...
      ./tests/integration/... ./tests/memory/...`, `npm run build` e `npm test` em `web/`, e `npx playwright test` em
      `tests/e2e/`; corrigir o que falhar e rodar de novo

---

## Dependencies & Execution Order

### Ordem das fases

- **Fase 1 (Setup e portões)**: T001 bloqueia todas as outras; T002 a T007 em paralelo.
- **Fase 2 (Foundational)**: depende de T001 e T006/T007; **bloqueia** todas as histórias.
- **Fase 3 (US8 núcleo, MVP)**: depende da Fase 2.
- **Fase 4 (US2)**: depende da Fase 2 e de T034/T035 (US8 núcleo).
- **Fase 5 (US1)**: depende da Fase 4 (host e central) e de T028 (`CancelTenant`).
- **Fase 6 (US4)** e **Fase 7 (US5)**: dependem da Fase 4; US4 antes de US5 só para reaproveitar a página (T090 edita a de T083).
- **Fase 8 (US3)**: depende de US4 (amostras do servidor em T080) e de US5 (fila, para o desligamento ordenado).
- **Fase 9 (US7)**: depende de US2 e US1 (tenant ativo e suspenso) e dos gates T003 e T005; a cota usa o plano de US3 (T095).
- **Fase 10 (US6)**: depende de US1 e da Fase 2 (inventário T038); T128 usa tarefas das fases 6 a 9.
- **Fase 11 (US8 continuação)**: depende de US2, US1 e US6.
- **Fase 12 (Polish)**: depende de tudo o que for entregue.

### Dependências entre tarefas

- T009 → T010 → T011; T013 → T014 → T015 → T016; T018 → T019…T023 e T024; T014 e T027 → T048; T028 → T029, T068, T087.
- T034 depende de T010, T015, T018, T026; T035 → T036 → T081, T088, T117.
- T045 → T046, T047; T048 e T049 → T050; T051 e T052 → T068.
- T060 → T063; T061 → T062 → T073; T065 → T066 → T067 e T068.
- T079 → T080 → T081; T094 → T095 → T096 → T097.
- T107 e T108 → T109 → T110 → T111, T112, T113 → T114.
- T124 → T125 → T134 e T135; T038 e T062 → T138 → T139, T140 → T141 → T143.

### Parallel Opportunities

- Fase 1: T002 a T007.
- Fase 2: T008, T012, T016, T017 (testes); T019 a T023 (cada um mexe em um pacote diferente).
- Fase 3: T032, T033, T039, T040, T041.
- Fase 4: T042, T043, T044, T051, T056, T057, T058.
- Fase 5: T059, T061, T065, T067, T074, T075, T076, T077.
- Fases 6 e 7 podem andar juntas depois de T028, mudando só `operations_handlers.go` na ordem T082 → T089.
- Fase 9: T105 e T106; T119 e T120 depois do contrato estável.
- Fase 10: T121, T122, T130, T131, T132.

### Exemplo de paralelismo (Fase 2)

```text
T008  Test internal/db/pool_test.go
T012  Test internal/db/nosqldb_test.go
T016  Test internal/platformdb/legacy_test.go
T017  Test internal/secrets/keyring_test.go
```

depois de T018:

```text
T019  appenv      T020  gittokens      T021  connections      T022  aikeys      T023  provisioning
```

## Implementation Strategy

### MVP primeiro (atualização segura)

1. Fases 1 e 2: emenda, portões, banco roteado, plataforma, chaves por tenant, configuração e modo.
2. Fase 3 (US8 núcleo): a instalação atual vira standalone sem ação manual e o admin acumula o perfil de plataforma.
3. **Parar e validar**: Cenário 1 e a suíte de regressão do app atual. Esta é a primeira entrega: não muda nada para quem
   usa hoje, e tudo o que vem depois se apoia nela.

### Entrega incremental

1. Fases 4 e 5 (US2 e US1): o multi-tenant existe e atende uma segunda empresa (todo o P1 do spec, exceto a conversão).
2. Fases 6 e 7 (US4 e US5): operação e fila globais.
3. Fase 8 (US3): limites e planos (protege o servidor; base da cobrança).
4. Fase 9 (US7): proxy de IA (medição por app e chave protegida). Pode andar em paralelo com a Fase 8 com outra pessoa.
5. Fase 10 (US6) e Fase 11 (US8 continuação): portabilidade, conversão e importação.
6. Fase 12: memória com 50 tenants, documentação, acessibilidade, segurança e a suíte inteira.

### Regras de segurança da entrega

- O modo padrão é sempre `standalone`: nenhuma fase pode mudar o comportamento de uma instalação atual sem a pessoa ter
  escolhido o multi-tenant.
- A migração do banco nunca apaga o original e é retomável; qualquer tarefa que altere a migração precisa do teste de falha
  injetada (T016).
- Cada fase termina com a memória medida quando mexe em banco, fila ou proxy (princípio I), e o resultado vai ao
  `docs/release-checklist.md`.

## Cobertura dos requisitos

| Grupo da spec | Tarefas |
|---|---|
| Central e super admins (FR-001 a FR-004, FR-002a/b, FR-003a/b) | T046, T047, T049, T050, T054, T055, T056, T057 |
| Ciclo de vida (FR-005 a FR-009, FR-006a, FR-007a, FR-008a) | T060 a T077, T015, T134 |
| Subdomínios e roteamento (FR-010 a FR-013, FR-010a) | T027, T048, T049, T051, T052, T053, T070 |
| Limites e planos (FR-014 a FR-020c, FR-019a, FR-020a/b) | T094 a T104 |
| Operação global e fila (FR-021 a FR-026, FR-021a) | T079 a T091 |
| Segregação (FR-027 a FR-030, FR-027a, FR-028a) | T008 a T024, T121 a T127, T131 |
| Proxy de IA (FR-031 a FR-040) | T105 a T120 |
| Integrações, tarefas e observabilidade (FR-042 a FR-046) | T030, T128, T129, T130, T051, T052 |
| Modos de instalação (FR-041 a FR-041i) | T025, T026, T032 a T041, T124, T125, T133 a T143 |

## Notes

- [P] = arquivos diferentes e sem dependência de tarefa incompleta.
- [Story] amarra cada tarefa à história para rastreabilidade; US8 aparece em duas fases porque o núcleo (MVP) não depende do
  multi-tenant e a conversão e a importação dependem.
- Cada história deve ser concluível e testável sozinha; os testes (Test) falham antes de implementar.
- Fazer commit local ao fim de cada tarefa ou grupo coerente (diretriz do AGENTS.md); nunca fazer push.
- Evitar: tarefas vagas, mesmo arquivo em paralelo, dependências entre histórias que quebrem a independência.
