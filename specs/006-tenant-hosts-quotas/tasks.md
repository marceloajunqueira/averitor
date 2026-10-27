---

description: "Lista de tarefas do Averitor: Servidor por tenant, cotas e operação na central"
---

# Tasks: Servidor por tenant, cotas e operação na central

**Input**: documentos de design em `/specs/006-tenant-hosts-quotas/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição exige testes de integração para as etapas e o plano lista como propriedades obrigatórias:
limite nunca ultrapassado em pedidos simultâneos, nenhuma perda de arquivo ao mover (dados **e** backups), origem intacta em falha ou cancelamento,
nenhum dado de servidor visível a pessoas de tenant, comportamento idêntico em standalone e no multi-tenant sem servidores remotos, e memória
da central abaixo de 512 MB. Os testes ("Test") vêm **antes** da implementação da história (devem falhar primeiro).

**Organization**: tarefas por user story, em ordem de prioridade: US1 e US2 (P1, o MVP), US3 a US6 (P2) e US7 (P3). Numeração das histórias
(a mesma do spec): US1 Servidor do tenant (criar, mover, reatribuir); US2 Cota por tenant; US3 Operação da central; US4 Medidores na lista de tenants;
US5 Operação do tenant com cota; US6 Menu lateral da central; US7 Agente só aceita a central. **US6 e US7 não dependem das outras** e podem andar em paralelo.

**Ambiente**: Go em `/home/averitor/.local/go/bin` (`export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`); sem gcc,
portanto sem `-race`. `tests/integration` precisa de `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`. Toda tarefa de
código termina com `go build ./...`, `go vet ./...` e os testes da área; as de front-end, com `npm run build`, `npm test` e `npm run i18n-lint` em `web/` e
o Playwright de `tests/e2e/` (`cd tests/e2e && npx playwright test <arquivo>`) quando houver cenário. Validação com dois servidores reais é manual (quickstart).
Rotas novas que alteram estado precisam entrar na auditoria (existe `tests/integration/audit_coverage_test.go`) e textos novos nos dois catálogos (`pt-BR` e `en-US`).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US7 conforme spec.md
- Caminhos exatos nas descrições; restrições do `data-model.md` citadas literalmente

## Path Conventions

Repositório único (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `tests/`, `docs/`. Pacotes: `internal/tenantlimits` (cota, uso, alertas; já existe só o `doc.go`),
`internal/wshosts` (colocação, movimentação do tenant, histórico de servidor), `internal/platform` (tenants e a leitura agregada da lista).

---

## Phase 1: Setup

- [X] T001 Baseline antes de mexer: `go build ./... && go vet ./... && go test ./...` (com `GIT_CONFIG_*`), `cd web && npm test && npm run build && npm run i18n-lint` e `cd tests/e2e && npx playwright test`; anotar a contagem de testes e confirmar tudo verde (a falha de horário em `TestAIUsageReportFiltersAndValidatesTheQuery` nos primeiros minutos após 00:00 UTC é conhecida e não é desta spec)
- [X] T002 [P] Baseline de memória: `go test ./tests/memory -run 'Hosts|TestAgentStays' -v` e registrar os números atuais (rodada de saúde com 40 hosts falsos, RSS do agente) numa seção "Baseline (T002)" no fim de `specs/006-tenant-hosts-quotas/research.md`, para comparar com SC-010 na T094

---

## Phase 2: Foundational (bloqueia todas as histórias)

**Objetivo**: banco, regra pura da cota, uso agregado, CPU reservada por colocação, medidor compartilhado e códigos de erro. Nada daqui muda o comportamento visível por si só.

- [X] T003 Test: `internal/platformdb/tenant_quotas_migration_test.go` — a `0006` aplica sobre um banco na `0005` com tenants, colocações em dois hosts e um tenant sem colocações: `tenants.host_id` = servidor mais frequente nas colocações do tenant e `local` quando não há; colunas novas com os padrões do data-model; tabelas novas vazias; reaplicar não falha; os dois índices únicos de `tenant_moves` (um ativo por tenant e **um** em andamento em toda a central) recusam o segundo registro
- [X] T004 Criar `internal/platformdb/migrations/0006_tenant_servers_quotas.sql` conforme data-model.md: `ALTER TABLE tenants ADD COLUMN host_id TEXT` (nulo, **sem** `REFERENCES`), `host_placements.cpu_millis INTEGER NOT NULL DEFAULT 0`, `workspace_hosts.cpus INTEGER NOT NULL DEFAULT 0`, `workspace_hosts.cpu_percent REAL NOT NULL DEFAULT 0`, `workspace_hosts.allowed_origins TEXT NOT NULL DEFAULT ''`, `host_moves.tenant_move_id TEXT`; tabelas `tenant_limits` (`tenant_id` PK; `memory_mb`, `cpu_millis`, `disk_mb`, `max_running`, `max_created` nulos, "≥ 1; `NULL` = sem limite"; `updated_at`, `updated_by`), `tenant_usage` (`tenant_id` PK; `mem_bytes`, `cpu_millis`, `disk_bytes`, `running`, `created`, `measured_at`), `tenant_limit_state` (`(tenant_id, limit)` PK, `limit ∈ {memory, cpu, disk, running, created}`, `band INTEGER` com 0, 80 ou 100, `updated_at`), `tenant_moves` (`state` ∈ `queued`, `stopping`, `copying`, `awaiting_cleanup`, `done`, `failed`, `canceled`; `UNIQUE (tenant_id) WHERE state IN ('queued','stopping','copying')` e `UNIQUE ((1)) WHERE state IN ('stopping','copying')`), `tenant_move_apps` (`(move_id, app_id)` PK; `from_host TEXT NOT NULL` (o servidor onde o app está); `state` ∈ `pending`, `copying`, `copied`, `switched`, `failed`, `canceled`), `host_samples` (`(host_id, ts)` PK); o `UPDATE tenants SET host_id` do backfill (servidor mais frequente nas colocações, senão `local`); a T003 passa
- [X] T005 [P] Test: `internal/tenantlimits/limits_test.go` — `Admit` (função pura): sem limite sempre passa; cada limite (`memory`, `cpu`, `disk`, `running`, `created`) recusa quando `reservado + novo > máximo` e aceita quando é igual; o próprio app não conta no reservado; `needs > max` quando um único ambiente já é maior que o limite; com vários estourados devolve o primeiro na ordem fixa `running`, `memory`, `cpu`, `disk`, `created`; o disco **não é reservado**: recusa só quando o total medido já atingiu o limite (`medido ≥ max`) e aceita abaixo disso, sem somar o limite de disco do app que vai ligar; o uso real de CPU nunca decide recusa
- [X] T006 Criar `internal/tenantlimits/limits.go`: tipos `Limits` (campos ponteiro, nulo = sem limite), `Usage` (reservado e medido), `Request` (`MemBytes`, `CPUMillis`, `DiskBytes`, `AppID`), `Band(used, max)` (0, 80, 100), `LimitError{Limit, Current, Max, Needs}` com `LimitExceeded() bool`, e `Admit(l Limits, u Usage, r Request) *LimitError` na ordem da T005; a T005 passa
- [X] T007 [P] Test: `internal/tenantlimits/store_test.go` — `Put` valida "inteiros ≥ 1 ou vazios" (0 e negativos → `ErrInvalid`), todos nulos remove a linha, `Get` sem linha = sem limites; `View` junta limites, `tenant_usage` e o reservado agregado de `host_placements` (só `state='placed'` com `running=1` ou reserva pendente); faixas 80/100; `overLimit` quando algum uso passa do limite; `Views` devolve todos os tenants numa agregação (sem uma consulta por tenant)
- [X] T008 Criar `internal/tenantlimits/store.go`: `Store{DB *db.DB}` com `Get`, `Put(ctx, tenantID, Limits, actor)`, `View(ctx, tenantID) (*View, error)` e `Views(ctx) (map[string]*View, error)`; `View` = `{Limits, Usage, OverLimit, MeasuredAt}` com itens `{used, limit, available, band}` como em `contracts/central-api.md`; a T007 passa
- [X] T009 [P] Test: `internal/tenantlimits/usage_test.go` — o job `uso-tenants`: `disk_bytes` soma a última medição de **cada** app (ligado ou não), `mem_bytes`/`cpu_millis` só dos ligados, `running` e `created`, `measured_at` preenchido; idempotente (rodar duas vezes não duplica); tenant sem apps grava zeros; ambiente recém-ligado sem amostra conta zero sem falhar
- [X] T010 Criar `internal/tenantlimits/usage.go`: `UsageJob{Apps *apps.Repo, DB *db.DB, Plat *db.DB}` com `Run(ctx)` que trata **só o tenant do `ctx`** (o `per(...)` já executa uma vez por tenant; não percorrer os demais), usando `metrics.Latest` e `Apps.Workspaces` gravando `tenant_usage`; registrar `per("uso-tenants", 30*time.Second, 0, usageJob.Run)` em `cmd/averitor/main.go` junto de `per("metricas", …)`, só no multi-tenant; a T009 passa
- [X] T011 [P] Extrair o medidor de `web/src/pages/OperationsPage.ts` para `web/src/components/meter.ts`: `meter({label, used, limit, format, band})` com `role="meter"`, `aria-valuenow/min/max`, valor numérico visível, proporção e o estado **em texto** ("perto do limite" a 80%, "acima do limite" a 100%), sem depender só de cor; `limit` nulo mostra o valor e "sem limite" sem barra; `OperationsPage.ts` passa a usá-lo sem mudança visual; vitest em `web/src/components/meter.test.ts`; os e2e existentes de Operação continuam passando
- [X] T012 Plumbing de CPU reservada: `PlaceRequest.CPUMillis` e `Placement.CPUMillis` em `internal/wshosts/placement.go` (gravar `cpu_millis` no INSERT e no UPDATE da reserva); `workspaces.Placer.Place` ganha `cpuMillis int64` em `internal/workspaces/service.go` (interface e a chamada, com `int64(res.CPUs*1000)`) e `ServiceAdapter.Place`; atualizar os testes que implementam ou chamam `Place` (`internal/wshosts/placement_test.go`, `internal/workspaces/*_test.go`, `tests/integration/hosts_placement_test.go`); as colocações já existentes recebem `cpu_millis` no *backfill* da subida (`wshosts.BackfillCPU`, a partir dos recursos efetivos do app; ligado na T033); teste: a colocação grava `cpu_millis`, uma segunda reserva do mesmo app o atualiza e uma colocação antiga com `cpu_millis=0` é preenchida
- [X] T013 [P] Catálogos de textos e erros novos, nos dois idiomas, em `web/src/i18n/pt-BR.json`, `web/src/i18n/en-US.json` e `internal/i18n/catalogs/{pt-BR,en-US}.json`: `error.tenant.limit.memory|cpu|disk|running|created` (com `{current}`, `{max}`), `error.tenant.moving`, `error.tenant.move_refused` (com `{reason}`), `error.tenant.host_invalid`, `error.tenant.limit_invalid`, `error.host.per_tenant_only`, `error.host.has_tenants`, `error.host.bad_origin`, e as mensagens de alerta `alert.tenant_over_limit` (faixa 80 e 100), `alert.limits_overcommit`; as mensagens para quem edita (`tenant.limit.*`, `tenant.moving`) em linguagem simples e com o próximo passo ("avise o administrador"), sem termos técnicos nem nomes de servidor; `npm run i18n-lint` passa
- [X] T014 Mapear os erros de domínio novos para a API em `internal/api/` (onde `writeErr` e `apierr` traduzem erros): `tenantlimits.LimitError` → `409 tenant.limit.<limit>` com `params{limit,current,max,needs}`; `wshosts.MovingError` e `platform.ErrTenantMoving` (**definido aqui**, em `internal/platform/tenants.go`, para a fase compilar sozinha; a T030 só o usa) → `409 tenant.moving`; `wshosts.ErrMoveRefused` com motivo → `409 tenant.move_refused`; teste de tabela em `internal/api/errors_tenant_test.go`

**Checkpoint**: migração aplicada, `Admit`/`Store`/uso prontos e testados, `cpu_millis` gravado. As histórias podem começar.

---

## Phase 3: User Story 1 - O tenant vive em um servidor escolhido (Priority: P1) 🎯 MVP

**Goal**: o super admin escolhe o servidor ao criar o tenant; todos os ambientes dele rodam lá; mover o tenant inteiro com cópia conferida de dados e backups, fila, manutenção e troca atômica; reatribuir quando o servidor foi perdido.

**Independent Test**: com dois servidores ativos, criar um tenant no segundo, ligar dois apps (ambos no segundo, mesmo com o primeiro mais folgado); mover o tenant para o primeiro e ver ambientes, código, arquivos e backups no destino; cancelar no meio e ver a origem intacta.

### Tests for User Story 1 (escrever primeiro; devem falhar)

- [X] T015 [P] [US1] Test: `internal/wshosts/tenantplace_test.go` — com `Placer.PerTenant=true`: o único candidato é o servidor do tenant (`tenants.host_id`, nulo = local), mesmo com outro servidor mais folgado; `draining` **aceita** os ambientes do tenant; `disabled` → `NoCapacityError` com motivo; indisponível → `HostUnavailableError`; `lost` → `LostError`; agente incompatível recusa; capacidade (memória reservada e disco) continua conferida, sem escolher outro servidor; tenant com movimentação em `queued`/`stopping`/`copying` → `MovingError` (inclusive app nunca colocado); com `PerTenant=false` (standalone) o comportamento da 005 permanece idêntico
- [X] T016 [P] [US1] Test: `internal/wshosts/tenantmove_test.go` — `Preview` (resumo: apps, ligados, bytes de dados e de backups, espaço do destino já descontando movimentações ativas e na fila; motivos `disk`, `same_host`, `dest_state`, `active_move`, `tenant_state`, `agent_outdated`); `Start` enfileira e a fila roda **uma por vez** (segunda mostra `position`); fluxo completo `queued → stopping → copying → awaiting_cleanup` com 2 apps (um ligado, backups nos dois) sobre `wshoststest.Fake`: ligado é desligado primeiro, pasta e backups conferidos no destino, troca atômica de todas as colocações e de `tenants.host_id` numa transação, ambientes ficam desligados (FR-006a); falha no 2º app remove do destino o 1º já copiado e deixa tudo na origem; cancelamento em `queued`, `stopping` e `copying`; **recuperação** na subida (estados ativos viram `failed`, destino `copied` é limpo, manutenção encerrada); sem progresso por 10 min → cancelada como travada; `ConfirmCleanup` só apaga pasta e backups antigos se a colocação ainda está no destino e marca `done`; `CleanupPending` ao remover o app; `Reassign` só com o servidor atual `lost`; **tenant sem nenhum ambiente**: só troca `tenants.host_id`, sem cópia; **colocação mista**: o app fora do servidor do tenant é copiado do servidor onde está (`from_host` por app), a prévia o lista em `misplaced`, apps já no destino não são copiados e a troca os deixa todos no destino; `TenantMoving(ctx, tenantID)` é verdadeiro em `queued`/`stopping`/`copying`
- [X] T017 [P] [US1] Test: `internal/runtime/docker/transfer_test.go` — `ExportData`/`ImportData`/`CommitImport`/`DiscardImport` com `kind`: `data` = `workspaces/{id}` com preparo em `workspaces/.import-{id}` (padrão quando ausente); `backups` = `backups/{id}` com preparo em `backups/.import-{id}`; `kind` desconhecido → erro; manifesto por tipo; hard links e sockets contam como hoje
- [X] T018 [P] [US1] Test: `tests/contract/agent_runtime_test.go` — rotas `export`, `import`, `import/commit` e `DELETE import` com `?kind=backups` ponta a ponta contra o agente em processo; `kind` inválido → `400`; `GET /v1/status` traz `features` com `copy-kind`; a central recusa mover para ou de um agente sem `copy-kind` (`reason=agent_outdated`)
- [X] T019 [P] [US1] Test: `internal/platform/tenants_host_test.go` — `Create` com `HostID`: servidor `available` ou local aceito, `draining`/`disabled`/`lost`/inexistente → `ErrHostInvalid`; sem `HostID` e com mais de um servidor ativo usa o sugerido (maior folga); só o local, ignora; `Suspend` e `Remove` devolvem `ErrTenantMoving` enquanto há movimentação em `queued`/`stopping`/`copying` e voltam a valer depois de `done`/`failed`/`canceled` (FR-009b); remover tenant em `awaiting_cleanup` apaga também a cópia antiga (pelo gancho de remoção por app já existente, sobre as linhas `host_moves` em `awaiting_cleanup` criadas na troca)
- [X] T020 [P] [US1] Test: `tests/integration/tenant_move_test.go` — central com dois hosts (agentes em processo com Docker falso), tenant com 2 apps (1 ligado) e backups: preview → mover → durante a cópia ligar, criar, suspender e remover são recusados com `tenant.moving` → conferir arquivos, bytes e sha256 e os backups listados no destino → ambientes desligados → `confirm-cleanup` apaga a origem; repetir com cancelamento e com o agente de destino caindo no meio (origem intacta e tenant funcionando); duas movimentações em fila; tenant **sem ambientes** (só troca o servidor); tenant com **colocação mista** (um app em cada servidor) termina todo no destino; remover o tenant em `awaiting_cleanup` apaga as cópias antigas nos dois servidores
- [X] T021 [P] [US1] Test: `tests/integration/tenant_server_test.go` — criar tenant com servidor e ver os ambientes só nele; capacidade esgotada recusa sem usar outro servidor e alerta o super admin; servidor `draining` com tenant vinculado continua criando e ligando; remover servidor com tenant → `409 host.has_tenants`; servidor perdido → reatribuir (`POST /central/tenants/{id}/server` com o slug em `confirm`) → ambientes recriados vazios; no multi-tenant `GET /platform/hosts/{id}/environments`, `POST /platform/environments/{appId}/move` e `/platform/tenants/{id}/hosts` → `409 host.per_tenant_only`; em standalone esses mesmos caminhos continuam funcionando

### Implementation for User Story 1

- [X] T022 [US1] `internal/runtime/docker/transfer.go`: `ExportData`, `ImportData`, `CommitImport` e `DiscardImport` ganham `kind` (`data` | `backups`; pasta de origem e de preparo por tipo; `kind` desconhecido = erro); `streamHelper` e o auxiliar de exportação passam a montar `HostPath/backups` quando `kind=backups`; a T017 passa
- [X] T023 [US1] Agente, fio e cliente com `kind`: `internal/agentwire/wire.go` (parâmetro `kind`, `Features` e `FeatureCopyKind`), `internal/agent/files.go` (lê `?kind=`, `400` se inválido), `internal/agent/server.go` (`status` devolve `features`), `internal/agentclient/client.go` (envia `kind`, lê `features`), `internal/wshosts/runtime.go` (`Mover` com `kind`, `Local` adapter), `internal/wshosts/wshoststest/fake.go` (dados por `kind`); a T018 passa e `go build ./...` fica verde
- [X] T024 [US1] `internal/wshosts/move.go`: extrair `copyApp(ctx, appID, from, to, onProgress)` do `MoveService.run` (exporta, importa para o preparo, confere arquivos/bytes/sha256 e faz `CommitImport` de `data` **e** `backups`, **sem** trocar a colocação); o `run` por ambiente da 005 passa a usá-lo (agora também leva os backups) e mantém a troca imediata; atualizar `internal/wshosts/move_test.go` e `tests/integration/hosts_*` que dependem da assinatura
- [X] T025 [US1] `internal/wshosts/placement.go`: `Placer.PerTenant bool` e `TenantHost func(ctx, tenantID) (string, error)` (`tenants.host_id`, nulo = `local`); em `reserve`, com `PerTenant`: (1) `TenantMoving` (T026) verdadeiro → `MovingError`; (2) único candidato = servidor do tenant; (3) `tenantHostOK(h)` aceita `available` e `draining` e usa as recusas da 005 para `disabled`, `lost`, indisponível e incompatível; (4) a capacidade continua conferida; um app já colocado em **outro** servidor (colocação mista) continua nele até a movimentação do tenant; o caminho com `PerTenant=false` fica intacto; a T015 passa
- [X] T026 [US1] `internal/wshosts/tenantmove.go` (1/3 — pedido e fila): `TenantMoveService{Store, Router, Env}`; `Preview(ctx, tenantID, toHost)` com o resumo e os motivos da T016 (cada app medido no servidor **onde está**; os que estão fora do servidor do tenant voltam em `misplaced`) (espaço = `DiskUsage` + tamanho dos backups de cada app, **dentro do limite de segurança do destino e descontando o que as movimentações ativas e da frente ainda ocupam**); `Start` valida de novo, grava `tenant_moves` + `tenant_move_apps` em `queued` e acorda o *worker*; `List`, `Latest(tenantID)` e `TenantMoving(ctx, tenantID) bool` (a **única** consulta de "tenant em manutenção", usada pelas T025, T030 e T047); só um tenant em andamento por vez; um tenant em `awaiting_cleanup` não aceita nova movimentação
- [X] T027 [US1] `internal/wshosts/tenantmove_run.go` (2/3 — execução): *worker* único; `stopping` (chama `Env.StopTenantEnvs` e espera até 10 min que todos estejam parados, senão `failed` antes de copiar); `copying` app a app com `copyApp`, **a partir de `tenant_move_apps.from_host`**, progresso em `bytes_copied`/`apps_done`, colocações em `state='moving'`; **vigia de travada** (sem mudança em `copied_bytes` por 10 min cancela o app e falha com o motivo); **troca atômica** numa transação (`host_placements.host_id`, `state='placed'`, `running=0`, `pending_since=NULL` de todos os apps; `tenants.host_id`; `tenant_move_apps.state='switched'`; uma linha `host_moves` por app em `awaiting_cleanup` com `tenant_move_id`; `tenant_moves.state='awaiting_cleanup'`); falha ou cancelamento remove do destino os apps `copied` (`RemoveDataDir` e backups copiados, `DiscardImport`) e devolve as colocações a `placed`; nunca religa ambiente
- [X] T028 [US1] `internal/wshosts/tenantmove_cleanup.go` (3/3 — limpeza e recuperação): `Cancel` (vale em `queued`, `stopping`, `copying`); `ConfirmCleanup` por app (reaproveita `MoveService.cleanOld`: só apaga pasta e backups de origem se `host_placements.host_id = to_host`) e leva `tenant_moves` a `done`; `CleanupPending(tenantID)` para a remoção do tenant; `Recover(ctx)` na subida (`stopping`/`copying` → `failed`, destino dos apps `copied` limpo, colocações a `placed`, manutenção encerrada, `queued` mantidos); `Reassign(ctx, tenantID, toHost)` só com o servidor atual `lost` (sem cópia: `Forget` das colocações e troca de `tenants.host_id`); a T016 passa
- [X] T029 [US1] `internal/tenantlife/tenantlife.go`: extrair de `Env.suspend` a função `StopTenantEnvs(ctx, tenantID, reason)` (cancela a fila do tenant e `RequestStop` de cada ambiente ligado/iniciando/com erro) e usá-la na suspensão e na movimentação (motivo `tenant_moving`); `tenantlife_test.go` continua verde
- [X] T030 [US1] `internal/platform/tenants.go`: `CreateInput.HostID`; interface `HostChooser{Suggest(ctx) (string, error); Valid(ctx, hostID) error}` em `Tenants.Hosts` (evita ciclo com `wshosts`); `Create` valida/sugere o servidor e grava `tenants.host_id`; `Tenants.Guard func(ctx, tenantID) error` (ligado a `TenantMoving`) consultado por `Suspend` (`internal/platform/lifecycle.go`) e `Remove` (`internal/platform/removal.go`) → `ErrTenantMoving`; `Tenant` ganha `HostID` e `HostName`; a T019 passa
- [X] T031 [US1] `internal/wshosts/tenanthost.go` (implementa `HostChooser`: sugestão por maior folga, validação `available`/local) e `internal/wshosts/store.go`/`view.go`: contagem e lista de tenants por servidor (`tenantList{id,name,apps,running}`), `Remove` recusa com `ErrHasTenants` (`host.has_tenants`), `Overview` traz `tenants`; testes em `internal/wshosts/store_test.go`
- [X] T032 [US1] API: `internal/api/central_moves_handlers.go` (`GET …/move/preview?to=`, `POST …/move`, `GET …/move`, `GET /central/moves`, `POST …/move/cancel`, `POST …/move/confirm-cleanup`, `POST /central/tenants/{id}/server`), `internal/api/central_tenants_handlers.go` (create aceita `hostId`; lista e detalhe trazem `hostId`, `hostName`, `move`; o detalhe traz `misplaced`), `internal/api/hosts_handlers.go` (no multi-tenant: `409 host.per_tenant_only` nas rotas por ambiente e nas regras; `host.has_tenants`); auditoria `tenant.move.start|cancel|done|cleanup|fail` e `tenant.server.reassign`; contratos de `contracts/central-api.md`; testes de handler em `internal/api/central_moves_handlers_test.go`; `audit_coverage_test` verde
- [X] T033 [US1] Fiação em `cmd/averitor/main.go` e `cmd/averitor/hosts.go`: no multi-tenant, `Placer.PerTenant=true` e `TenantHost` lendo `tenants.host_id`; `TenantMoveService` (com `Env` = `tenantlife.StopTenantEnvs`), `Recover` no boot e o *worker* ligado ao contexto do processo; `Tenants.Guard` e `Tenants.Hosts` (T030/T031); montagem das rotas da T032 em `cmd/averitor/central.go`; ligar a limpeza de cópias antigas em `awaiting_cleanup` ao `workspaceRemover.RemoveDataDir` e ao `Hooks.RemoveData` (remover app ou tenant apaga a cópia antiga; T019 e T020) e chamar o *backfill* de `cpu_millis` (T012) no boot; standalone não muda; `go test ./cmd/... ./tests/integration -run 'Tenant|Hosts'` passa (T020, T021)
- [X] T034 [P] [US1] `web/src/central/api.ts`: tipos `TenantMove`, `MovePreview`, `TenantRow` com `hostId`/`hostName`/`move`, e funções `movePreview`, `startMove`, `moveStatus`, `moves`, `cancelMove`, `confirmMoveCleanup`, `reassignServer`, `createTenant` com `hostId`
- [X] T035 [US1] `web/src/components/TenantServerPanel.ts`: servidor atual do tenant; "Mover tenant" com seleção do destino (só `available`, diferente do atual), **resumo** da `preview` (ambientes, ligados, disco, posição na fila) e confirmação; estado da movimentação (fila com posição, desligando, copiando com progresso por app e total, aguardando limpeza com "Apagar a cópia antiga", falha com o motivo); cancelar; lista os ambientes **fora do servidor do tenant** (`misplaced`) com o aviso de que a movimentação os junta; reatribuir quando o servidor está `lost` (digitar o slug); atualização a cada 2 s com `region role="status"`; sem nomes técnicos para pessoas de tenant (só existe na central)
- [X] T036 [US1] `web/src/central/CentralTenantPage.ts`: incluir `TenantServerPanel` e **retirar** `TenantHostsRules` (regras permitir/exclusivo) do multi-tenant (FR-016); **remover** `web/src/components/TenantHostsRules.ts` (só a página do tenant na central o usava) e os textos dele nos catálogos
- [X] T037 [US1] `web/src/central/CentralTenantsPage.ts`: formulário de criação com o servidor do tenant (campo só quando há mais de um servidor ativo; sugestão pré-selecionada; lista via `hostsApi.list`); com só o servidor local, não pergunta
- [X] T038 [US1] `web/src/components/HostsPanel.ts`: no multi-tenant (central) mostrar, por servidor, os **tenants** que ele hospeda (nome, ambientes, ligados) em vez do diálogo "Ambientes" e do mover por ambiente; esvaziar continua só marcando o estado; standalone mantém a tela da 005
- [X] T039 [US1] Textos de interface nos dois catálogos para o painel do servidor do tenant, o diálogo de mover, os estados e a lista por servidor (`web/src/i18n/{pt-BR,en-US}.json`); `npm run i18n-lint` passa
- [X] T040 [US1] Test: e2e `tests/e2e/tenant_server.spec.ts` (+ casos em `tests/e2e/support.ts` para as rotas novas) — criar tenant escolhendo o servidor; abrir o diálogo, ver o resumo, confirmar, acompanhar a fila e o progresso, cancelar, "Apagar a cópia antiga"; tenant com servidor perdido → reatribuir; servidores multi-tenant listam tenants e não ambientes; vitest dos componentes novos; build do front verde

**Checkpoint**: US1 funciona e é testável sozinha (sem cota). `go test ./internal/... ./tests/integration -run 'Tenant|Hosts'`, e2e e `npm test` verdes.

---

## Phase 4: User Story 2 - Cota de memória, CPU e disco por tenant (Priority: P1) 🎯 MVP

**Goal**: limites globais por tenant (memória, CPU, disco, ambientes ligados e criados), recusa de ligar e criar com mensagem clara, à prova de pedidos simultâneos, alertas em 80% e 100% e aviso de sobrealocação.

**Independent Test**: `maxRunning=2` → ligar 2 e recusar o 3º com a mensagem; desligar um e ligar de novo; repetir para memória, CPU, disco e apps criados; 20 pedidos simultâneos nunca passam do limite.

### Tests for User Story 2 (escrever primeiro; devem falhar)

- [X] T041 [P] [US2] Test: `internal/wshosts/tenantquota_test.go` — `reserve` com cota: recusa por `running`, `memory`, `cpu` e `disk` com `LimitError` (limite, atual, máximo; o disco recusa só com o total medido ≥ limite); **20 chamadas simultâneas** de `Place` do mesmo tenant com `maxRunning=3` aceitam exatamente 3; reservar de novo o mesmo app não conta duas vezes; reduzir o limite abaixo do uso não desliga nada e impede novas ligações; sem linha em `tenant_limits` o comportamento é o atual; standalone (sem limites) intacto; **ordem**: manutenção do tenant, depois cota, depois escolha do servidor (a cota recusa antes de gastar capacidade do servidor)
- [X] T042 [P] [US2] Test: `internal/tenantlimits/guard_test.go` — `AdmitCreate`: recusa quando `created` já está no máximo (contagem **ao vivo** dos apps do tenant), 20 criações simultâneas respeitam o limite (bloqueio por tenant), recusa com `tenant.moving` durante a movimentação, sem limite passa
- [X] T043 [P] [US2] Test: `internal/tenantlimits/alerts_test.go` — o job `limites-tenant` alerta ao **subir** de faixa (80, depois 100) uma vez por faixa e por limite (`tenant_limit_state`), sem repetir enquanto a faixa não muda e rearmando ao cair; cria o alerta do admin do tenant e o `platform_alerts` `tenant_over_limit` com `params.band`; sobrealocação: soma das cotas de memória dos tenants de um servidor acima de `mem_total × limite%` gera `limits_overcommit` sem bloquear
- [X] T044 [P] [US2] Test: `tests/integration/tenant_quota_test.go` — ponta a ponta com a central: definir limites (`PUT /central/tenants/{id}/limits`), ligar até o limite e ver a recusa com a mensagem e o código `tenant.limit.running`; limite de memória menor que **um** ambiente → o ambiente nunca liga e a mensagem diz `needs > max`; criar app acima de `maxCreated`; reduzir abaixo do uso → `overLimit`; `GET …/limits` e criação de tenant com `limits`; auditoria `tenant.limits`; `overcommit` na resposta do `PUT`

### Implementation for User Story 2

- [X] T045 [US2] `internal/wshosts/placement.go`: na **mesma transação** de `reserve`, antes de gravar a reserva, carregar `tenant_limits` e `tenant_usage` do tenant e somar `Σ mem_bytes`, `Σ cpu_millis` e `COUNT(*)` das colocações `state='placed'` do tenant com `running=1` ou reserva pendente, **excluindo o próprio app**, e chamar `tenantlimits.Admit` (T006; o disco usa `tenant_usage.disk_bytes`, sem reserva, e recusa com `medido ≥ limite`) nos dois caminhos (app já colocado e novo; também sem servidores remotos); depende da T025; a T041 passa
- [X] T046 [US2] `internal/workspaces/service.go`: reconhecer `LimitExceeded()` e `MovingError` como recusas amigáveis em `asSoftFailure` (o ambiente só continua desligado, sem erro técnico nem nome de servidor) e propagar o erro para a mensagem da API (T014); teste em `internal/workspaces/*_test.go`
- [X] T047 [US2] `internal/tenantlimits/guard.go` (`Guard{Plat, CountApps func(ctx, tenantID) (int, error), Moving func(ctx, tenantID) bool /* = TenantMoving da T026 */}` com `sync.Mutex` por tenant) e `internal/apps/service.go`: `Create` chama `Limits.AdmitCreate` antes de criar o app (`apps.Service.Limits` opcional, nulo no standalone); fiação em `cmd/averitor/main.go`; a T042 passa
- [X] T048 [US2] `internal/tenantlimits/alerts.go`: job `limites-tenant` (60 s, registrado com `per(...)`: uma execução por tenant, com o `ctx` dele) com `tenant_limit_state`, alerta do admin do tenant (serviço de alertas do tenant, sob `orgctx`) e `platform.Alerts` `tenant_over_limit` (24 h de desduplicação adicional); `OvercommitCheck(ctx)` ao salvar um limite e a cada hora como job **global** (`sched.Register`, por servidor, `limits_overcommit`); registrar os jobs em `cmd/averitor/main.go`; chaves de mensagem nos catálogos de `internal/i18n/catalogs`; a T043 passa
- [X] T049 [US2] API: `internal/api/central_limits_handlers.go` (`GET` e `PUT /api/v1/central/tenants/{id}/limits` → `{limits, usage, overLimit, overcommit}`; valida "inteiros ≥ 1 ou vazios" → `400 tenant.limit_invalid`), `internal/api/central_tenants_handlers.go` (create aceita `limits`; detalhe traz `limits` e `usage`), auditoria `tenant.limits` (sem segredos); a T044 passa
- [X] T050 [P] [US2] `web/src/components/QuotaCard.ts`: card com um medidor (T011) por item (memória, CPU, disco, ambientes ligados e criados: usado, limite, disponível), "sem limite" quando nulo e "acima do limite" em texto; usado na página do tenant (central) e na Operação do tenant (US5); vitest `web/src/components/QuotaCard.test.ts`
- [X] T051 [US2] `web/src/central/CentralTenantPage.ts` e `web/src/central/api.ts`: seção **Cota** (5 campos numéricos, vazio = sem limite, salvar, aviso de sobrealocação e consumo atual via `QuotaCard`); `web/src/central/CentralTenantsPage.ts`: campos de cota opcionais no formulário de criação
- [X] T052 [P] [US2] `web/src/components/workspace-state.ts` e `web/src/pages/EditorFramePage.ts`: mostrar ao abrir um ambiente recusado a mensagem do limite (`tenant.limit.*` com o limite e o uso) ou "o tenant está em manutenção" (`tenant.moving`), em linguagem simples e com o próximo passo, sem nome de servidor; textos nos dois catálogos; vitest
- [X] T053 [US2] Test: e2e `tests/e2e/quota.spec.ts` — editar a cota na página do tenant, salvar, ver o aviso de sobrealocação e o consumo; criação de tenant com cota; recusa de abrir ambiente mostrando o limite; `npm run i18n-lint` e `npm test` verdes

**Checkpoint**: US1 + US2 entregam o MVP: tenant com servidor próprio, movimentável, com cota. `go test ./internal/... ./tests/integration`, e2e e vitest verdes.

---

## Phase 5: User Story 3 - Tela de operação da central (Priority: P2)

**Goal**: tela Operação na central com um card por servidor (memória, CPU, disco, reservado, ligados, histórico de 24 h), a lista de tenants com consumo e, por tenant, os ambientes individuais, com desligamento com motivo.

**Independent Test**: com ambientes ligados em dois tenants e dois servidores, ver um card por servidor e os tenants com consumo, abrir um tenant, ordenar por memória e desligar um ambiente com motivo.

### Tests for User Story 3 (escrever primeiro; devem falhar)

- [X] T054 [P] [US3] Test: `internal/runtime/docker/status_test.go` e `tests/contract/agent_runtime_test.go` — `Status` traz `CPUs` e `CPUPercent` (diferença entre duas leituras de `/proc/stat` guardada no cliente; a primeira leitura devolve 0), o agente os repassa em `cpus`/`cpuPercent`; agente antigo sem os campos → a central grava 0 e a tela mostra "—"
- [X] T055 [P] [US3] Test: `internal/wshosts/samples_test.go` — `Health.Run` grava uma amostra por verificação (`host_samples`: memória, disco e CPU usados), `Samples(hostID, hours)` devolve só as últimas 24 h (`hours` de 1 a 24; fora disso erro), o expurgo diário apaga o que passa de 7 dias e preserva o resto; **alerta de proteção**: a verificação cria `platform_alerts` `server_capacity` (só para o super admin, desduplicado por 24 h) quando a memória ou o disco usado passa de `mem_limit_pct`/`disk_limit_pct` do servidor, sem repetir enquanto continuar acima, e nenhum alerta chega aos admins dos tenants
- [X] T056 [P] [US3] Test: `internal/api/central_ops_handlers_test.go` — `GET /central/operations`: um item de `servers` por servidor (memória/disco total, usado e reservado, `cpu.cores`, ligados, tenants, `protecting`), `tenants` com `usage` e `hostId`; filtros `tenant=`/`host=` e ordenação `mem|cpu|disk|tenant` com `order`; histórico `…/servers/{id}/history?hours=`; `GET /platform/environments` traz `hostId` e `hostName`; só super admin acessa; tenant comum recebe 403/404
- [X] T057 [P] [US3] Test: e2e `tests/e2e/central_operations.spec.ts` — cards de servidores com medidores e histórico, lista de tenants ordenável e filtrável, expandir um tenant e ver ambientes, desligar com motivo (campo obrigatório), atualização automática a cada 30 s (relógio simulado), estado vazio e de erro, CPU "—" para agente antigo

### Implementation for User Story 3

- [X] T058 [US3] CPU do host: `internal/runtime/docker/status.go` (`Status.CPUs`, `Status.CPUPercent` com `metrics.HostCPU` estático no cliente), `internal/agentwire/wire.go` e `internal/agent/server.go` (`cpus`, `cpuPercent` no status), `internal/agentclient/client.go`, `internal/wshosts/store.go` (`StatusInfo.CPUs/CPUPercent` e `RecordStatus` gravam `workspace_hosts.cpus/cpu_percent`), `Local.Status`; a T054 passa
- [X] T059 [US3] `internal/wshosts/samples.go` (`RecordSample`, `Samples(ctx, hostID, hours)`, `PurgeSamples(ctx, olderThan)`) e `internal/wshosts/health.go` (grava a amostra a cada verificação, inclusive do servidor local); job diário `hosts-amostras` (expurgo acima de 7 dias) em `cmd/averitor/main.go`; `Health` cria o alerta de proteção (`server_capacity`) descrito na T055; a T055 passa
- [X] T060 [US3] `internal/wshosts/view.go`: `Overview` ganha `cpus`, `cpuPercent` e ambientes ligados por servidor (a quantidade de tenants já vem da T031); `internal/api/hosts_handlers.go` expõe os campos novos em `GET /platform/hosts`
- [X] T061 [US3] API: `internal/api/central_ops_handlers.go` (`CentralOpsAPI{Hosts, Usage, Tenants, Samples}` com `GET /api/v1/central/operations` e `GET …/servers/{id}/history`, `refreshSeconds: 30`), `internal/api/platform_ops_handlers.go` (`hostId`/`hostName` por ambiente a partir de `host_placements` e filtro `host=`), montagem em `cmd/averitor/central.go`/`main.go` com o guarda `CentralAuth`; auditoria do desligamento já existente permanece; a T056 passa
- [X] T062 [US3] `web/src/central/api.ts`: tipos e funções `operations`, `serverHistory`, `environments`, `stopEnvironment`; `web/src/central/CentralApp.ts`: rota `operations` e entrada no `NAV` (o menu lateral da US6 reaproveita a lista)
- [X] T063 [US3] `web/src/central/CentralOperationsPage.ts`: cards de servidor (medidores de memória, CPU e disco com reservado, ligados e histórico de 24 h em SVG acessível com tabela alternativa), alerta de proteção, lista de tenants (consumo e proporção da cota, ordenável e filtrável por tenant e servidor), expandir um tenant para ver seus ambientes (app, estado, servidor, memória, CPU, disco) e **Desligar** com motivo obrigatório; atualiza a cada 30 s sem recarregar e para ao sair da tela; estados de carregando, vazio e erro; "—" onde o agente é antigo
- [X] T064 [US3] Textos de interface da tela Operação da central nos dois catálogos; `npm run i18n-lint` e `npm test` verdes; a T057 passa

**Checkpoint**: US3 funciona sozinha sobre o uso agregado e os servidores (com ou sem cota definida).

---

## Phase 6: User Story 4 - Medidores de consumo na lista de tenants (Priority: P2)

**Goal**: a lista de tenants mostra, por tenant, memória, CPU e disco somados dos ambientes, ligados e criados e o servidor, com a proporção da cota quando houver.

**Independent Test**: com três tenants de consumos diferentes, cada linha mostra a soma correta; o que tem cota mostra a proporção e destaca 80%/100% com cor e texto; a lista abre em menos de 2 s com 50 tenants.

### Tests for User Story 4 (escrever primeiro; devem falhar)

- [ ] T065 [P] [US4] Test: `internal/platform/tenantview_test.go` — a leitura da lista junta `tenants`, `tenant_hosts`, `tenant_usage`, `tenant_limits`, reservado de `host_placements`, nome do servidor e movimentação ativa **em um número fixo de consultas** (não cresce com o número de tenants: 5 e 50 tenants usam o mesmo número); ordenação por `memory`, `cpu` e `disk`; "medindo" (`measuredAt` vazio) quando não há linha de uso
- [ ] T066 [P] [US4] Test: e2e `tests/e2e/central_tenants_meters.spec.ts` — três tenants (sem cota, a 85%, acima do limite) com valores e texto de estado corretos, "sem limite", "medindo", ordenação por consumo, ausência de nome de servidor fora da central; teste de acessibilidade (axe) da lista

### Implementation for User Story 4

- [ ] T067 [US4] `internal/platform/tenantview.go` (`TenantRows(ctx, filter, sort)` sobre `tenantlimits.Store.Views` e as tabelas da T004) e `internal/api/central_tenants_handlers.go` (`list` devolve `usage`, `hostId`, `hostName`, `move` e aceita `sort=name|memory|cpu|disk`); a T065 passa
- [ ] T068 [US4] `web/src/central/CentralTenantsPage.ts`: colunas de memória, CPU e disco com o medidor da T011 (proporção da cota e estado em texto; valor e "sem limite" sem cota; "medindo" sem dado), ambientes ligados/criados, servidor e ordenação por consumo; sem consulta por tenant (uma chamada à lista); `web/src/central/api.ts` com os tipos; a T066 passa
- [ ] T069 [US4] Textos da lista (rótulos dos medidores, estados "acima do limite", "perto do limite", "medindo", "sem limite") nos dois catálogos; `npm run i18n-lint` verde

**Checkpoint**: US4 funciona sobre o uso agregado (a cota da US2 só afeta a proporção exibida).

---

## Phase 7: User Story 5 - A operação do tenant mostra a cota, não o servidor (Priority: P2)

**Goal**: no multi-tenant, a Operação do admin do tenant mostra só os ambientes dele e o card de cota; nenhum dado de servidor aparece em nenhuma tela ou resposta para pessoas de tenant. Standalone igual a hoje.

**Independent Test**: como admin de um tenant com cota, ver os ambientes e o card de cota sem card de servidor; num standalone, o card do servidor continua.

### Tests for User Story 5 (escrever primeiro; devem falhar)

- [ ] T070 [P] [US5] Test: `internal/api/operations_handlers_test.go` — com `OperationsAPI.Quota` definido (multi-tenant) a resposta **omite** `server` e traz `quota{hasLimits, usage}` (`hasLimits=false` sem limites); sem `Quota` (standalone) a resposta é **idêntica à atual** (comparação com o JSON de referência, com `server` e sem `quota`)
- [ ] T071 [P] [US5] Test: `tests/integration/tenant_no_server_leak_test.go` — como admin e como user de um tenant num servidor remoto de nome reconhecível, percorrer as rotas `/api/v1/` de operação, apps, editor, alertas, auditoria e avisos e garantir que **nem o nome, nem o id, nem o endereço** do servidor aparecem em nenhuma resposta (SC-006)
- [ ] T072 [P] [US5] Test: e2e `tests/e2e/tenant_operations_quota.spec.ts` — Operação do tenant (multi-tenant): só ambientes do tenant, card de cota com usado/limite/disponível, "sem limite" sem cota, nenhum card de servidor; standalone mantém o card do servidor

### Implementation for User Story 5

- [ ] T073 [US5] `internal/api/operations_handlers.go`: campo `Quota func(ctx, tenantID) (*tenantlimits.View, bool)` e a resposta com `quota`; com `Quota` definido, `server` é omitido; `cmd/averitor/main.go` liga `Quota` a `tenantlimits.Store.View` **somente** no multi-tenant; as T070 e T071 passam
- [ ] T074 [US5] `web/src/pages/OperationsPage.ts` e `web/src/api/types.ts`: com `quota` presente, esconder o card do servidor e mostrar o `QuotaCard` (T050); sem `quota`, a tela fica idêntica; textos nos dois catálogos; a T072 passa

**Checkpoint**: US5 entregue; depende da US2 (`QuotaCard` e `View`).

---

## Phase 8: User Story 6 - Menu lateral na central (Priority: P2)

**Goal**: o menu superior da central vira um menu lateral esquerdo, no padrão visual e de comportamento do menu dos tenants.

**Independent Test**: abrir a central em tela larga e estreita, navegar por todas as seções só com o teclado e ver o mesmo padrão do menu dos tenants nos temas claro e escuro.

### Tests for User Story 6 (escrever primeiro; devem falhar)

- [ ] T075 [P] [US6] Test: e2e `tests/e2e/central_shell.spec.ts` — menu fixo em tela larga com as seções (Tenants, Operação, Servidores, Super admins, Auditoria, Login) e o item atual com `aria-current="page"`; em tela estreita o menu desliza, fecha ao escolher e devolve o foco; navegação só por teclado e foco visível; pessoa, idioma e sair no rodapé; temas claro e escuro; e as rotas da central entram em `tests/e2e/accessibility.spec.ts` (axe) com o diálogo de criar tenant aberto

### Implementation for User Story 6

- [ ] T076 [US6] Extrair o CSS do menu (`aside`, `.brand`, `nav`, `.headline`, itens, gaveta, rodapé) de `web/src/components/AdminShell.ts` para `web/src/components/shell-styles.ts` e fazer o `AdminShell` importá-lo; nenhuma mudança visual (os e2e do admin e `accessibility.spec.ts` continuam verdes)
- [ ] T077 [US6] `web/src/central/CentralShell.ts`: mesma estrutura do `AdminShell` (marca, seções, ícones do `icons.ts`, item atual, pessoa/idioma/sair, gaveta em tela estreita, `aria-label` e `aria-current`); itens Tenants, Operação, Servidores, Super admins, Auditoria e Login; `web/src/central/CentralApp.ts` troca o `<header>` pelo shell e remove o CSS antigo; as rotas por *hash* continuam
- [ ] T078 [US6] Textos do menu (`central.nav.operations` e demais) e rótulos de acessibilidade nos dois catálogos; `npm run build`, `npm test`, `npm run i18n-lint` e a T075 verdes

**Checkpoint**: US6 entregue, independente das outras.

---

## Phase 9: User Story 7 - O agente do servidor só aceita a central (Priority: P3)

**Goal**: o agente aceita, opcionalmente, só pedidos de origens autorizadas; o teste de conexão explica quando a origem é a causa; a tela de cadastro mostra o valor pronto.

**Independent Test**: configurar `AGENT_ALLOW_CIDR` com a origem da central e ver o teste passar; chamar de outra origem com o token certo e ver `403 origin_forbidden`; valor errado de propósito e ver "origem não autorizada".

### Tests for User Story 7 (escrever primeiro; devem falhar)

- [ ] T079 [P] [US7] Test: `internal/agent/origin_test.go` — lista vazia = desligado; origem pública vale pelo socket; par privado/loopback/*link-local* usa o **último** item de `X-Forwarded-For` (item forjado no começo não vale); sem o cabeçalho vale o socket; origem fora da lista → `403 origin_forbidden` **antes** do token, sem consumir a cota de falhas e sem diferença de corpo entre token certo e errado; origem autorizada com token errado → `401` e conta a falha; valores inválidos em `AGENT_ALLOW_CIDR` fazem o agente recusar subir com mensagem clara; o log de origem recusada sai no máximo uma vez por minuto por origem e nunca contém token
- [ ] T080 [P] [US7] Test: `tests/contract/agent_runtime_test.go` e `tests/integration/hosts_api_test.go` — o cliente traduz `origin_forbidden` para `ErrOriginForbidden`; "Testar conexão" devolve "origem não autorizada" (distinto de "token inválido"); `allowedOrigins` em `POST/PATCH /platform/hosts` valida IP/CIDR ("no máximo 16", sem espaços; inválido → `400 host.bad_origin`) e `install.env` traz `AGENT_ALLOW_CIDR` quando houver valor
- [ ] T081 [P] [US7] Test: e2e em `tests/e2e/hosts.spec.ts` — o formulário de cadastro aceita "Origem da central (opcional)", mostra a recomendação e o `AGENT_ALLOW_CIDR` pronto em "variáveis do servidor"; valor inválido mostra erro

### Implementation for User Story 7

- [ ] T082 [US7] `internal/agent/origin.go` (`ParseAllow(string) ([]netip.Prefix, error)`, `OriginOf(r)` com a regra do par privado) e `internal/agent/server.go` (`auth` checa a origem **antes** do token); `cmd/averitor/agent.go` lê `AGENT_ALLOW_CIDR` e falha ao subir com valor inválido; a T079 passa
- [ ] T083 [US7] `internal/agentwire/wire.go` (`CodeOriginForbidden`), `internal/agentclient/client.go` (`ErrOriginForbidden`) e `internal/wshosts/service.go` (`Test` devolve a verificação "origem não autorizada" com a orientação de conferir `AGENT_ALLOW_CIDR`); a parte de cliente da T080 passa
- [ ] T084 [US7] `allowed_origins` do servidor: `internal/wshosts/store.go` (`Create`/`Update` com validação via `netip`, "no máximo 16"), `internal/api/hosts_handlers.go` (campo `allowedOrigins`, `host.bad_origin`, `install.env` com `AGENT_ALLOW_CIDR`), `deploy/compose.agent.yaml` (variável `AGENT_ALLOW_CIDR: ${AGENT_ALLOW_CIDR:-}`); a T080 passa
- [ ] T085 [US7] `web/src/components/HostsPanel.ts` e `web/src/api/hosts.ts`: campo "Origem da central (opcional)" no cadastro e na edição, texto recomendando definir, `AGENT_ALLOW_CIDR` nas variáveis de instalação; textos nos dois catálogos; a T081 passa

**Checkpoint**: US7 entregue, independente das outras.

---

## Phase 10: Polish & Cross-Cutting

- [ ] T086 [P] Test: `tests/integration/tenant_compat_test.go` — **regressão de compatibilidade (SC-008)**: multi-tenant só com o servidor local e **sem** limites: criar tenant, apps, ligar, desligar e backup se comportam como antes (colocação no local, nenhuma recusa nova, nenhuma tela de servidor); standalone: `GET /api/v1/operations` com `server` e sem `quota`, colocação por ambiente da 005 e rotas por ambiente funcionando; migração `0006` sobre uma instalação com tenants existentes não pede ação; reverter a imagem para a anterior abre o banco
- [ ] T087 [P] Test: `tests/integration/tenant_list_perf_test.go` — 50 tenants com uso, limites e movimentação: `GET /api/v1/central/tenants` abre em menos de 2 s e faz um número fixo de consultas (SC-004)
- [ ] T088 [P] Test: `tests/memory/tenant_quota_test.go` — central com 20 tenants e 11 hosts falsos, os jobs `uso-tenants`, `limites-tenant` e `hosts-saude` rodando e uma movimentação de tenant simulada com 2 GB em *pipe*: RSS do Averitor abaixo de 512 MB (SC-010) e custo da rodada proporcional ao número de hosts; registrar os números
- [ ] T089 [P] Acessibilidade e tema escuro (FR-082): incluir em `tests/e2e/accessibility.spec.ts` a Operação da central, a lista de tenants com medidores, o diálogo de mover tenant, o formulário de cota e o card de cota da Operação do tenant, nos temas claro e escuro, sem violações
- [ ] T090 [P] Documentação: `deploy/README.md` (seção "Hosts de ambientes" atualizada: servidor por tenant, escolher na criação, mover o tenant, esvaziar, cota, Operação da central, `AGENT_ALLOW_CIDR` com exemplo e a recomendação de `ipAllowList` no Traefik), `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md` (criar tenant com servidor, definir cota, mover, ler a Operação) e `docs/integracoes.md` (`AGENT_ALLOW_CIDR`, `features` do agente, erros comuns: "origem não autorizada", "agente desatualizado")
- [ ] T091 [P] Atualizar `specs/005-workspace-hosts/` (`research.md` R6 e `tasks.md` T071/T072): registrar que a movimentação passou a copiar **backups** e que no multi-tenant a unidade é o tenant (referência à 006); sem mudar o que a 005 entregou
- [ ] T092 Atualizar `MEMORY.md` (decisões da 006, variáveis `AGENT_ALLOW_CIDR`, pendências) condensando o histórico antigo em `docs/historico-decisoes.md` para ficar perto de 6 KB
- [ ] T093 Revisão do código novo e dos pontos de contato (`placement`, `tenantmove*`, `tenantlimits`, `agent/origin`, `workspaces`, `apps`, `tenantlife`, `platform`) por um agente de revisão, corrigindo os achados com testes
- [ ] T094 Rodar a suíte completa: `go build ./...`, `go vet ./...`, `go test ./...` (com `GIT_CONFIG_*`), `cd web && npm test && npm run build && npm run i18n-lint`, `cd tests/e2e && npx playwright test`, `go test ./tests/memory -v`; comparar a memória com o baseline da T002 e registrar os números (SC-004, SC-010) no `MEMORY.md`
- [ ] T095 Validação manual com servidores reais seguindo `quickstart.md` (passos 1 a 16), anotando os tempos (SC-001: criar tenant escolhendo o servidor, meta < 2 min; SC-004: lista com 20 tenants; SC-005: achar na Operação o tenant e o ambiente que mais consomem, meta < 30 s; mover um tenant) e registrando no `MEMORY.md` o que **não** foi testado contra servidores reais

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: sem dependências.
- **Foundational (Phase 2)**: depende do Setup e **bloqueia** US1 a US5; **US6 e US7 não dependem dela** (só front-end e agente) e podem começar já.
- **US1 (P1)** depende da Foundational (T004, T012, T013, T014). **US2 (P1)** depende da Foundational e, na T045, da T025 (mesma função `reserve`).
- **US3** depende da Foundational (uso e servidores) e, para a lista de tenants por servidor, da T031. **US4** depende da Foundational e da US1 (`hostName` e `move`). **US5** depende da US2 (`QuotaCard` T050 e `View`). **US6** e **US7** são independentes (US7 é mais simples depois da US1 por tocar `hosts_handlers.go`, mas não depende dela).
- **Polish (Phase 10)**: depois das histórias desejadas.

### Within Each User Story

- Tests (falhando) → tipos e pacote de domínio → colocação e movimentação → API → fiação em `cmd/` → front-end → textos → e2e.
- No Go, `internal/wshosts/placement.go` é editado pelas T012, T025 e T045 (nesta ordem); `internal/wshosts/move.go` pela T024; `internal/api/central_tenants_handlers.go` pelas T032, T049 e T067 (nesta ordem); `web/src/central/CentralTenantPage.ts` pelas T036 e T051; `web/src/central/CentralTenantsPage.ts` pelas T037, T051 e T068; `web/src/components/HostsPanel.ts` pelas T038 e T085.

### Parallel Opportunities

- Setup: T002 com T001.
- Foundational: T005, T007, T009, T011 e T013 em paralelo (arquivos diferentes); T003 antes de T004.
- US1: T015 a T021 (testes) em paralelo; T034 em paralelo com o back-end.
- US2: T041 a T044 em paralelo; T050 e T052 em paralelo.
- US3: T054 a T057 em paralelo. US4: T065 e T066. US5: T070 a T072.
- **US6 e US7 inteiras em paralelo com tudo** por duas pessoas diferentes (arquivos disjuntos).

### Parallel Example: User Story 1 (testes)

```text
Task: "Test: internal/wshosts/tenantplace_test.go (T015)"
Task: "Test: internal/wshosts/tenantmove_test.go (T016)"
Task: "Test: internal/runtime/docker/transfer_test.go com kind (T017)"
Task: "Test: tests/contract/agent_runtime_test.go com kind=backups (T018)"
Task: "Test: internal/platform/tenants_host_test.go (T019)"
Task: "Test: tests/integration/tenant_move_test.go (T020)"
Task: "Test: tests/integration/tenant_server_test.go (T021)"
```

---

## Implementation Strategy

### MVP First (US1 + US2)

1. Setup e Foundational (T001 a T014).
2. US1 (T015 a T040): servidor por tenant e mover o tenant inteiro. **Parar e validar** com o quickstart 3, 4, 9, 10, 11, 12 e 13.
3. US2 (T041 a T053): cota. **Parar e validar** com o quickstart 5.
4. Entregar o MVP: o super admin decide onde cada cliente vive e quanto ele pode usar.

### Incremental Delivery

1. MVP → Operação da central (US3) → medidores (US4) → operação do tenant com cota (US5): cada uma testável sozinha.
2. US6 (menu lateral) e US7 (origem do agente) podem entrar a qualquer momento; a US6 é a mais barata e visível.
3. Polish: compatibilidade (T086), desempenho e memória (T087, T088), acessibilidade (T089), documentação e validação manual.

### Pendências herdadas (fora desta spec)

- Gate T004 e validação manual T083 da spec 005 (Traefik com WebSocket e dois servidores reais) continuam valendo; esta spec **depende** deles para a movimentação ser confiável em servidores reais.
- Limite rígido de 98%, fila global justa, cota de IA e planos continuam na spec 004 ou em especificação futura.
