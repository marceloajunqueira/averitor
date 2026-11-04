---

description: "Lista de tarefas do Averitor: Backup dos apps publicados (volumes persistentes e variáveis)"
---

# Tasks: Backup dos apps publicados (volumes persistentes e variáveis)

**Input**: documentos de design em `/specs/007-published-app-backup/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição exige testes de integração para etapas e adaptadores (sucesso, falha, retomada idempotente) e o
quickstart lista propriedades obrigatórias: nenhum segredo legível no arquivo, restauração idêntica, estado anterior intacto em falha, nenhum backup de
workspace perdido na migração de layout, só administradores, mesma estrutura no standalone e no multi-tenant, e memória abaixo de 512 MB. Os testes
("Test") de cada história vêm **antes** da implementação (devem falhar primeiro). Serviços externos (Coolify, Docker, Drive, S3) são **simulados**:
isso será dito ao final e registrado no `MEMORY.md`.

**Organization**: tarefas por user story, em ordem de prioridade: US1 e US2 (P1, o MVP), US3 e US5 (P2) e US4 (P3). Numeração do spec: US1 Backup
automático; US2 Restaurar; US3 Acompanhar, configurar e limite de volumes; US4 Cobertura clara; US5 Monitorar na Operação. O **layout de pastas e a
migração dos backups de workspace** (FR-025 a FR-027) não são uma história: bloqueiam US1 e ficam na Fase 2. **US5 não depende de US2 a US4** e pode andar em paralelo depois da Fase 2.

**Ambiente**: Go em `/home/averitor/.local/go/bin` (`export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`); sem gcc,
portanto sem `-race`. `tests/integration` precisa de `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`. Toda tarefa de
código termina com `go build ./...`, `go vet ./...` e os testes da área; as de front-end, com `npx tsc --noEmit`, `npx vitest run` e `node scripts/i18n-lint.mjs`
em `web/` e o Playwright de `tests/e2e/` (`cd tests/e2e && npx playwright test <arquivo> --workers=1`) quando houver cenário. Validação com Coolify, Drive, S3 e
agente reais é manual (quickstart, seção 2). Rotas novas que alteram estado entram na auditoria (`tests/integration/audit_coverage_test.go`) e textos novos nos dois
catálogos (`web/src/i18n/pt-BR.json` e `en-US.json`, e `internal/i18n`).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US5 conforme spec.md
- Caminhos exatos nas descrições; restrições do `data-model.md` citadas literalmente

## Path Conventions

Repositório único (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `tests/`, `docs/`. Pacote novo `internal/pubbackup`; extração de `internal/backupcrypt`.

---

## Phase 1: Setup

- [ ] T001 Criar a migração `internal/db/migrations/0029_published_backups.sql` com `published_backup_settings` (`app_id` TEXT PK FK `apps.id`, `enabled` INTEGER padrão **1**, `limit_bytes` INTEGER NULL, `updated_at` TEXT) e `published_backup_state` (`app_id` PK, `coverage` TEXT `full|only_env|none|unmanaged`, `coverage_reason` TEXT `''|not_found_here|over_limit|no_volumes_access|disabled|publisher_unsupported`, `last_ok_at`, `last_error`, `last_error_at`, `volumes_bytes` INTEGER NULL, `measured_at`, `busy_op` TEXT `''|backup|restore`, `monitoring` TEXT `ok|unavailable`, `monitoring_reason` TEXT, `state` TEXT `running|stopped|unknown`); **na mesma migração**, recriar `metrics_samples` (criar nova, copiar todas as linhas, trocar, recriar o índice `metrics_ts`) com `CHECK (scope IN ('server','workspace','published'))`; teste de migração em `internal/db/migration_published_backups_test.go` (amostras antigas preservadas)
- [ ] T002 [P] Criar a migração `internal/platformdb/migrations/0008_volume_limits.sql`: `tenants.volume_limit_bytes INTEGER NULL` e `tenants.backup_folder TEXT NULL`; teste em `internal/platformdb/volume_limits_migration_test.go` (tenants existentes ficam com NULL; migração idempotente)
- [ ] T003 [P] Acrescentar a `internal/config/config.go` a variável opcional `PUBLISHED_BACKUP_CONCURRENCY` (inteiro de 1 a 4, padrão 1; erro de configuração fora disso) e documentá-la em `deploy/README.md` (só o nome e a descrição) e em `README.md`
- [ ] T004 [P] Acrescentar às configurações (standalone) `volumeLimitDefaultBytes` (padrão 5 GB = 5368709120; validar entre 100 MB e 2 TB) e `backupLayout` (`v1|v2`) em `internal/settings/settings.go`, com teste em `internal/settings/settings_test.go`; no multi-tenant as mesmas chaves ficam em `platform_settings` (`volume_limit_default_bytes`, `backup_layout`) lidas por `internal/instancebackup/platformsettings.go`

---

## Phase 2: Foundational (bloqueia todas as histórias)

**Propósito**: cifra compartilhada, contratos do destino de publicação, auxiliar Docker, layout de pastas no destino (com migração) e o esqueleto do serviço.

### Cifra e contratos

- [ ] T005 Extrair `internal/instancebackup/crypt.go` para o pacote `internal/backupcrypt` (`NewEncryptWriter`, `NewDecryptReader`, `ErrBadBackup`, mesmo formato `AVBK1`), sem mudar o formato de bytes; `internal/instancebackup` passa a importá-lo e `crypt.go` some de lá; mover os testes de cifra para `internal/backupcrypt/crypt_test.go` e provar com um arquivo gerado **antes** da extração (fixture) que o formato é idêntico
- [ ] T006 [P] Acrescentar a `internal/providers/types.go` os tipos `Mount{Destination, Type ("volume"|"bind"), Name, Source, ReadOnly}`, `ErrNotLocal`, e as interfaces opcionais `VolumeSource` (`Mounts(ctx, app RemoteApp) ([]Mount, error)`) e `UsageSource` (`Usage(ctx, app RemoteApp) (state string, memBytes, cpuNanos uint64, err error)`), conforme `contracts/volume-source.md`; validadores `ValidMountPath` (absoluto, sem `..`, no máximo 255 caracteres) e `ValidVolumeName` (`[A-Za-z0-9][A-Za-z0-9._-]{0,127}`) com `internal/providers/mount_test.go`
- [ ] T007 Criar `internal/runtime/docker/published.go`: `FindContainers(ctx, labels, nameContains)`, `InspectMounts(ctx, id)` (inspeção de contêiner pelo proxy), `ContainerStats(ctx, id)` (reusa o parsing de `Stats` de `client.go`) e auxiliares efêmeros via `runHelperWith` com nome de prefixo `averitor-pubbackup-`, `NetworkMode none`, `CapDrop ALL` + `CHOWN/DAC_OVERRIDE/FOWNER`: `MeasureMount` (`du -sk -x`, prazo 30 s, `:ro`), `DumpMount` (`nice -n 19 tar -cf`, `:ro`, códigos 0 e 1 aceitos) e `LoadMount` (extrai para `/v/.avrestore-<id>`, `--numeric-owner`, troca o conteúdo **só depois** de extrair com sucesso, remove o temporário); limpeza dos auxiliares órfãos `averitor-pubbackup-*` na subida; testes com o fake Docker do pacote em `internal/runtime/docker/published_test.go` (incluindo tar real sobre uma árvore de exemplo, arquivo mudando durante a leitura e falha de extração deixando o volume intacto)
- [ ] T008 Criar `internal/providers/publisher/coolify/volumes.go` com `Mounts` e `Usage` do `Adapter`: seleciona contêineres por `coolify.managed=true` + `coolify.applicationId` ou UUID do recurso no nome/projeto; junta `Mounts` por `Destination`; descarta `/var/run/docker.sock`, binds sob `/var/run`, `/proc`, `/sys`, `/dev`, `tmpfs` e binds de arquivo único; sem contêiner, devolve `ErrNotLocal`; `Usage` soma os contêineres (estado, memória sem cache, CPU acumulada); recebe um `ContainerInspector` mínimo para teste; testes em `internal/providers/publisher/coolify/volumes_test.go` (app Dockerfile, app compose com vários contêineres, parado, ausente, montagens a descartar)
- [ ] T009 [P] Criar `internal/pubbackup/gate.go` com a interface `Gate{ Check(ctx, appID string) error }` e o erro `ErrVolumeLimit` (`code volume_limit_exceeded`, params `usedBytes`, `limitBytes`, `contact`) mais um `NopGate` (sempre libera), para as chamadas já poderem ser ligadas na US3 sem ciclo de pacotes

### Layout de pastas no destino e migração (FR-025 a FR-027)

- [ ] T010 Criar `internal/offsite/layout.go`: constantes de seção `SectionApps = "apps"`, `SectionWorkspaces = "workspaces"`, nomes reservados (`apps`, `workspaces`, `averitor-instance`) com `ReservedAppID(id) bool`, e `Section(store Store, name string) Store` (usa `Scoped` aninhado); garantir que `Scoped` **aninhe** nos três destinos: Drive (o `base` encadeia `root()`), S3 (prefixos concatenados) e local; testes em `internal/offsite/layout_test.go` e ajustes em `scope_test.go`/`gdrive_test.go`/`s3_test.go` provando `<raiz>/<tenant>/apps/<app>/<arquivo>` e `<raiz>/averitor-instance/…` inalterado
- [ ] T011 [P] Em `internal/offsite/gdrive.go` e `internal/offsite/s3.go` acrescentar operações de movimento no servidor para a migração: Drive `MoveFolder(ctx, id, newParent)` (`PATCH` com `addParents`/`removeParents`, sem copiar dados) e `RenameFolder`; S3 `Copy(ctx, from, to)` (`CopyObject` + conferência de tamanho) e `Delete` já existente (o objeto nunca fica ausente: copia, confere, apaga); testes com os servidores falsos existentes
- [ ] T012 Mudar `internal/runtime/docker/backup.go` (e `transfer.go`) para o layout local `<DataDir>/backups/workspaces/<appID>/` (`LocalBackupDir`, `backupBind` e os scripts `/b/$1/…` → `/b/workspaces/$1/…`) e manter o do Averitor na raiz; migração local idempotente `MigrateLocalLayout()` (`os.Rename` de `backups/<appID>` para `backups/workspaces/<appID>`, ignorando os nomes reservados) chamada na subida do cliente e do agente (`internal/agent/server.go`); atualizar `internal/agentwire/wire.go` (versão do protocolo) para o agente antigo ser recusado pela verificação de versão existente; testes em `internal/runtime/docker/backup_test.go` e `internal/agent/…_test.go`
- [ ] T013 Usar `offsite.Section(…, SectionWorkspaces)` em `internal/backups/external.go`/`backups.go` (listar, gravar, abrir, apagar) com **leitura dos dois layouts** enquanto `backupLayout=v1` (novo primeiro, depois o antigo: nada some da tela, FR-027); testes de regressão em `internal/backups/external_test.go` e `tests/integration/backups_external_test.go` (backups antigos continuam listados e restauráveis)
- [ ] T014 Criar `internal/offsite/migrate.go` com `MigrateLayout(ctx, store Store, kind, owner)`: mover `<raiz>/<appId>` → `<raiz>/workspaces/<appId>` (e, no multi-tenant, `<raiz>/<tenantId>/` → `<raiz>/<slug>/workspaces/`), idempotente e retomável (cada app é um passo; nomes reservados ignorados; segunda execução não altera nada), marca `backupLayout=v2` no destino só quando o layout antigo lista vazio; usado pelo job diário (antes do primeiro backup do dia) e por `POST /api/v1/backups/migrate-layout` (a rota entra na T034); testes em `internal/offsite/migrate_test.go` com Drive, S3 e local falsos (interrupção no meio e retomada, objeto nunca ausente)
- [ ] T015 Em `internal/instancebackup/platformsettings.go` (`TenantStandard.Store`) trocar a pasta do tenant para o **slug** (`tenants.backup_folder`, gravado no primeiro uso = slug atual; Drive: continua achando pela propriedade com o **id** e nomeando com o slug; S3/local: caminho literal que **não muda** quando o slug muda); em `internal/platform/rename.go` renomear a pasta do Drive ao renomear o slug (melhor esforço, falha vira alerta e não desfaz a renomeação); testes em `internal/instancebackup/service_test.go` e `internal/platform/rename_test.go` (backups acessíveis depois de renomear nos três destinos)

### Esqueleto do serviço

- [ ] T016 Criar `internal/pubbackup/repo.go` (`Repo` sobre `published_backup_settings` e `published_backup_state`: `Settings(appID)`, `SetEnabled`, `SetLimit`, `State(appID)`, `SaveState`, `ListManaged(orgID)`; limpar `busy_op` interrompido na subida marcando falha com nova tentativa; `enabled` padrão **1**) e `internal/pubbackup/limit.go` (`EffectiveLimit(ctx, orgID, appID)` com precedência app > tenant > padrão global, e `Band(used, limit)` = 0, 80 ou 100); testes em `internal/pubbackup/repo_test.go` e `limit_test.go`
- [ ] T017 Criar `internal/pubbackup/service.go` com `Service{Repo, Apps, Publishers (resolve o `providers.Publisher` e o `RemoteApp` do app, como `publications.Target`), Docker (T007), Remotes, Default, Settings, Alerts, Audit, DB, Log, Ctx, Now, Key}`, mapa `busy` com `begin/end` (um backup ou restauração por app) e semáforo de `PUBLISHED_BACKUP_CONCURRENCY`, `destination(ctx, orgID)` reaproveitando a lógica de `backups` (extrair o necessário de `internal/backups/external.go` para um helper comum em `internal/backups/destination.go` sem mudar comportamento) com a seção `apps`; `Coverage(ctx, app)` que devolve `full|only_env|none|unmanaged` + motivo (`publisher_unsupported`, `not_found_here`, `no_volumes_access`, `disabled`); registrar no `cmd/averitor/main.go`; testes em `internal/pubbackup/service_test.go` (cobertura em cada situação)

**Checkpoint**: contratos, auxiliar, layout e esqueleto prontos; as histórias podem começar.

---

## Phase 3: User Story 1 - Backup automático dos dados e variáveis (Priority: P1) 🎯 MVP

**Goal**: copiar periodicamente volumes e variáveis de todo app publicado gerenciado, cifrados, para o destino configurado.

**Independent Test**: app com volume e variáveis (uma secreta) → backup → arquivo em `apps/<app>/`, todos os arquivos e variáveis dentro, nada secreto legível ([quickstart](quickstart.md), seção 1).

### Tests for User Story 1

- [ ] T018 [P] [US1] Teste `internal/pubbackup/archive_test.go`: manifesto (`version:1`, `appId`, `createdAt`, `kind`, `publisher:"coolify"`, volumes por **caminho de montagem** com `bytes` e `sha256`, `envCount`), `env.json` com valor multilinha, vazio e com caracteres especiais, verificação de integridade, e `strings` no arquivo cifrado sem nenhum valor secreto nem conteúdo de volume (SC-003)
- [ ] T019 [P] [US1] Teste de integração `tests/integration/pubbackup_test.go` (fakes de Coolify, Docker, Drive e S3): backup completo com 2 volumes + variáveis em destino `both` (Padrão local + S3), app sem volumes (só variáveis, sem erro), app ausente no Docker (`only_env`, `not_found_here`), destino indisponível (local mantido, envio externo falho e alerta), app desligado (nada copiado), dois backups simultâneos (um recusado com `backup.busy`), retenção (nunca apaga o último bom), app excluído (externo permanece)

### Implementation for User Story 1

- [ ] T020 [US1] Criar `internal/pubbackup/archive.go`: `WriteArchive(ctx, w, key, manifest, env, volumes)` e `ReadArchive` em streaming (tar com `manifest.json`, `env.json`, `volumes/<n>.tar`; cifra de `internal/backupcrypt`; nome `<yyyymmddThhmmssZ>-<auto|manual|pre-restore>.avpub`; temporário `.tmp` escondido renomeado só no fim); rejeitar na leitura entradas com `..` ou caminho absoluto e caminho de montagem/nome de volume que não passem em `ValidMountPath`/`ValidVolumeName`
- [ ] T021 [US1] Implementar em `internal/pubbackup/service.go` `Backup(ctx, orgID, actorID, appID, kind)`: bloquear (`busy`), medir (`MeasureMount`; acima do limite → pular volumes com `coverage=only_env/over_limit` e alertar, as variáveis seguem), `Mounts` → `DumpMount` por montagem para a pasta temporária, `Publisher.ListEnv`, `WriteArchive`, conferir integridade (FR-018), gravar local (`<DataDir>/backups/apps/<appID>/`) e/ou enviar via `Store` da seção `apps` conforme `storage` (`local|external|both`; falha externa mantém o local e alerta); estados `pendente → em andamento (medindo, volume n/N, variáveis, cifrando, enviando) → concluído|falhou` em `published_backup_state`; falha de um app nunca interrompe os demais (FR-011)
- [ ] T022 [US1] Implementar `RunDaily(ctx)` e `runOrg` em `internal/pubbackup/service.go`: mesma hora e mesma retenção (`BackupRetentionDays`) das configurações de backup, apps em série por tenant, `MigrateLayout` (T014) antes do primeiro backup do dia, poda dos backups `auto` mais velhos que o prazo **sem apagar o último bom** e dos `.tmp` esquecidos; ligar em `internal/backups/backups.go` (`RunDaily` chama `pubbackup.RunDaily` logo depois dos workspaces) e no agendador `internal/scheduler`; `RemoveAll` do app **não** apaga o externo (FR-017)
- [ ] T023 [US1] Alertas (`published_backup.failed`, `published_backup.no_coverage`) via `internal/alerts` com o mesmo canal dos backups (alerta em até 15 min, SC-005) e auditoria (`published_backup.run`, com autor e app, sem valores de variáveis) via `internal/audit`; textos nos catálogos `internal/i18n`
- [ ] T024 [US1] Cobertura em `Coverage`: ao detectar app com publicação gerenciada pelo Averitor (`apps.publication`), criar `published_backup_settings` com `enabled=1` no primeiro ciclo (apps já publicados entram **ligados**, FR-012) e atualizar `published_backup_state.coverage`/`coverage_reason`; app publicado fora do Averitor não recebe linha (`unmanaged`)

**Checkpoint**: backup automático e manual (via serviço) funcionando e testado com fakes; MVP junto com a US2.

---

## Phase 4: User Story 2 - Restaurar o app publicado (Priority: P1)

**Goal**: devolver volumes e variáveis de um backup ao app e reiniciá-lo, com confirmação e desfazer.

**Independent Test**: apagar arquivos do volume e alterar variáveis; restaurar; arquivos idênticos (sha256), variáveis iguais ao backup, extras removidas, app reiniciado.

### Tests for User Story 2

- [ ] T025 [P] [US2] Teste de integração em `tests/integration/pubbackup_restore_test.go`: restauração completa (volumes idênticos por sha256, variáveis espelhadas: as ausentes no backup são **removidas**, `SyncEnv(set, remove)`), `dryRun` (lista `envAdd/envChange/envRemove` **só com nomes** e `mounts[].match`, não altera nada), `pre-restore` local criado antes, falha no meio (extração ruim deixa o volume anterior intacto e o app parado com o motivo), volume do backup acima do limite atual (`422 restore.volume_limit_exceeded` **antes** de sobrescrever qualquer dado), caminhos de montagem sem correspondência (`422 restore.mounts_missing` listando os caminhos), destino recriado (app apagado e publicado de novo; restauração pelos mesmos caminhos de montagem), confirmação ausente (`400 confirm_required`)

### Implementation for User Story 2

- [ ] T026 [US2] Implementar `Plan(ctx, appID, name)` (dry run) em `internal/pubbackup/restore.go`: lê o manifesto e `env.json` (decifra em streaming), casa as montagens atuais (`Mounts`) com as do backup **por caminho de montagem**, calcula `envAdd/envChange/envRemove` (nomes apenas, valores nunca devolvidos, FR-006) e `overLimit`; nunca altera nada
- [ ] T027 [US2] Implementar `Restore(ctx, orgID, actorID, appID, name)` em `internal/pubbackup/restore.go` na ordem: recusar se o volume do backup > limite efetivo; recusar se faltar montagem; `Backup(kind=pre-restore)` **só local**; `Publisher.Stop`; por montagem `LoadMount` (extrai para pasta temporária dentro do volume e troca no fim); espelhar variáveis (`SyncEnv`); `Publisher.Start`/`Restart`; um backup ou restauração por app (`busy`); falha deixa o `pre-restore` e o app parado com mensagem e "tentar de novo" (ligar de novo só é bloqueado pelo limite); auditoria `published_backup.restore`
- [ ] T028 [US2] Download do arquivo cifrado local e apagar backup em `internal/pubbackup/service.go` (`Open`, `Delete` local e externo; recusar durante `busy`; auditoria `published_backup.delete`)

**Checkpoint**: US1 e US2 completas (MVP) — backup e restauração por serviço, testados com fakes.

---

## Phase 5: User Story 3 - Acompanhar, configurar e limite de volumes (Priority: P2)

**Goal**: tela em Governança → Backups com a situação, backup manual, liga/desliga por app e o limite de volumes (padrão 5 GB) que impede ligar/reiniciar/republicar sem derrubar o app em execução.

**Independent Test**: ver o app listado com último backup, disparar backup manual, desligar o app; subir o volume acima do limite e ver a recusa de reiniciar em até 5 s com o app no ar, e ligar de novo após subir o limite.

### Tests for User Story 3

- [ ] T029 [P] [US3] Teste de integração `tests/integration/pubbackup_limit_test.go`: volume de 6 GB com limite 5 GB → `deploy`, `restart`, `rollback`, `unpin`, reinício por mudança de variável, gancho de deploy do Averitor e retomada de tenant respondem `422 volume_limit_exceeded` (params `usedBytes`, `limitBytes`, `contact`) em até 5 s, `Stop` e leituras nunca bloqueados, o app em execução permanece no ar, backup do volume pulado com alerta e variáveis copiadas; limite sobe ou volume diminui → ligar volta (FR-024); falha de medição **não bloqueia** (falha abre) e é registrada; reaproveita a medição de menos de 60 s; precedência app > tenant > padrão
- [ ] T030 [P] [US3] Teste de integração `tests/integration/pubbackup_api_test.go`: todas as rotas de `contracts/api.md` com `g.Admin` (membro comum e `AppManager` recebem `403`), `409 backup.busy`, `409 published_backup.disabled`, `422 published_backup.unsupported`, `PUT …/volume-limit` e `PUT /api/v1/volume-limits` recusados no multi-tenant com `403 volume_limit.central_only`, validação `100 MB ≤ bytes ≤ 2 TB` (`400 volume_limit.invalid`), auditoria de toda alteração (`volume_limit.set`, valor antigo e novo) e entradas novas em `tests/integration/audit_coverage_test.go`
- [ ] T031 [P] [US3] Teste e2e `tests/e2e/published-backup.spec.ts` (Playwright, `--workers=1`): painel "Apps publicados" em Backups mostra último backup, erro e destino; "Fazer backup agora" faz o item aparecer; desligar o app; confirmação de restauração mostra as diferenças sem valores; mensagem de limite excedido com a quem pedir

### Implementation for User Story 3

- [ ] T032 [US3] Implementar a medição e o `Gate` real em `internal/pubbackup/limit.go`: `Measure(ctx, appID)` (soma de `MeasureMount`, prazo 30 s, guarda `volumes_bytes`/`measured_at`, reaproveita medição de menos de 60 s, **falha abre**), `Check(ctx, appID)` devolvendo `ErrVolumeLimit` quando `volumes_bytes` passa de `EffectiveLimit`; destino remoto/sem volumes não é bloqueado (FR-022 só vale onde há medição); alerta `published_backup.over_limit` ao cruzar 100%
- [ ] T033 [US3] Ligar o `Gate` nos pontos de ação do Averitor: `internal/publications/actions.go` (`Deploy`, `Restart`, voltar versão, soltar commit), `internal/appenv/service.go` (reinício ao mudar variáveis), `internal/api/hooks_handlers.go` (deploy pelo gancho do **Averitor**) e `internal/tenantlife/tenantlife.go` (`Start` ao retomar); `Stop` nunca é bloqueado; mapear `ErrVolumeLimit` para `422 volume_limit_exceeded` em `internal/api/apierr`; passar o `Gate` no `cmd/averitor/main.go` (substitui o `NopGate`)
- [ ] T034 [US3] Criar `internal/api/published_backup_handlers.go` com as rotas do tenant de `contracts/api.md` (`GET /api/v1/published-backups`, `GET|POST /api/v1/apps/{id}/published-backups`, `PUT …/settings`, `POST …/{name}/restore` com `{confirm, dryRun}`, `DELETE …/{name}`, `GET …/{name}/download`, `POST /api/v1/backups/migrate-layout`), todas `g.Admin`; backup/restauração em segundo plano com o `Ctx` do processo (202); erros tipados via `apierr`; registrar em `cmd/averitor/main.go`
- [ ] T035 [US3] Rotas de limite em `internal/api/published_backup_handlers.go` e `internal/api/central*.go`: `GET /api/v1/volume-limits` (admin do tenant, só leitura, com `contact`), `PUT /api/v1/volume-limits` e `PUT /api/v1/apps/{id}/volume-limit` (**standalone**: `g.Admin`; multi-tenant: `403 volume_limit.central_only`), e as da central (`GET /api/v1/central/volume-limits`, `PUT …/default`, `PUT …/tenants/{id}/volume-limit`, `PUT …/tenants/{id}/apps/{appId}/volume-limit` que grava a exceção por app no banco do tenant); somente o super admin (ou o admin no standalone) escreve (FR-023); auditoria `volume_limit.set`
- [ ] T036 [P] [US3] Cliente e tipos web em `web/src/api/client.ts` e `web/src/api/types.ts` (`PublishedApp`, `PublishedBackup`, `RestorePlan`, `VolumeLimits`)
- [ ] T037 [US3] Painel "Apps publicados" em `web/src/pages/BackupsPage.ts` (novo componente `web/src/components/PublishedBackupsPanel.ts`): lista com cobertura, último backup, erro, destino e consumo ao lado do limite; "Fazer backup agora", liga/desliga por app, lista de backups com restaurar (tela de confirmação com o plano `dryRun`: montagens, variáveis a adicionar/alterar/remover **sem valores**) e apagar; linguagem não técnica ("dados do app"); textos em `web/src/i18n/pt-BR.json` e `en-US.json`; estados vazio, carregando e erro; acessibilidade WCAG 2.1 AA
- [ ] T038 [P] [US3] Tela de limites na central em `web/src/central/CentralBackupPage.ts` (e `web/src/central/api.ts`): padrão global, exceção por tenant e por app, uso atual; no standalone, a mesma edição em Configurações; ao tenant, só leitura com "peça aumento a …"; textos nos dois catálogos
- [ ] T039 [US3] Mensagem de recusa "acima do limite" na tela de publicação do app (`web/src/components/PublicationPanel.ts`) com tamanho, limite e a quem pedir; textos nos dois catálogos

**Checkpoint**: US3 funcional e testada; recusa por limite validada nos pontos de ação.

---

## Phase 6: User Story 5 - Monitorar o consumo na Operação (Priority: P2)

**Goal**: mostrar na tela de Operações estado, memória, processamento e armazenamento dos apps publicados gerenciados, com histórico de 7 dias.

**Independent Test**: app publicado rodando → Operações mostra os valores e eles mudam sob carga em até 1 min; parado → 0 de memória e CPU; outro servidor → "sem monitoramento" com motivo.

### Tests for User Story 5

- [ ] T040 [P] [US5] Teste `internal/metrics/collector_published_test.go` e `tests/integration/metrics_test.go`: segundo laço do `Collector` grava `scope='published'` (`workspace_id` = appId) com milésimos de núcleo a partir de `UsageSource` (app com vários contêineres somados), no máximo 1 amostra por minuto, app parado sem amostra de memória/CPU, `ErrNotLocal` marca `monitoring=unavailable`, poda de 7 dias, amostras de `workspace` antigas preservadas pela migração da T001
- [ ] T041 [P] [US5] Teste de integração `tests/integration/operations_published_test.go`: `GET /api/v1/operations` traz `publishedApps` (vazio e ausente de efeitos sem apps publicados), estado, `memBytes`, `cpuMillis`, `storageBytes`/`storageMeasuredAt`, `storageLimitBytes`, `storageBand` 0/80/100, "sem monitoramento" com `monitoringReason` e **sem valores inventados ou antigos**; `GET /api/v1/operations/history?scope=published&appId=` devolve a série; multi-tenant continua sem `server` (spec 006); apenas admin

### Implementation for User Story 5

- [ ] T042 [US5] Estender `internal/metrics/collector.go` com o laço dos apps publicados (usa `pubbackup.Repo.ListManaged` e `UsageSource.Usage`; reaproveita `millicores`; `ErrNotLocal` e destino sem a capacidade gravam `monitoring_reason`; falha de um app não impede os demais; custo de 1 chamada de stats por contêiner por tick) e `internal/pubbackup/usage.go` (estado do app, faixas 80/100% e alerta `published_backup.over_limit` ao cruzar 100%, FR-031)
- [ ] T043 [US5] Em `internal/api/operations_handlers.go` acrescentar `publishedApps` à resposta (campos de `contracts/api.md`) e `scope=published&appId=` em `history`; memória e CPU zeradas com o app parado; `storageBytes` vem da medição do limite (T032) com `storageMeasuredAt`; aditivo, nada muda sem apps publicados
- [ ] T044 [P] [US5] Seção "Apps publicados" em `web/src/pages/OperationsPage.ts` (e `web/src/api/types.ts`): estado, medidores de memória/CPU/armazenamento com `web/src/components/meter.ts`, destaque nas faixas 80%/100%, "sem monitoramento" com o motivo, histórico de 7 dias; textos nos dois catálogos; teste vitest do componente e cenário em `tests/e2e/published-backup.spec.ts`

**Checkpoint**: monitoramento funcionando, independente de US2 a US4.

---

## Phase 7: User Story 4 - Cobertura clara do que é e do que não é protegido (Priority: P3)

**Goal**: a tela nunca mostra backup aparentemente saudável quando não há cobertura.

**Independent Test**: app com destino em outro servidor → "só variáveis" com motivo; app publicado fora do Averitor → não aparece como protegido.

- [ ] T045 [P] [US4] Teste em `tests/integration/pubbackup_coverage_test.go` e e2e em `tests/e2e/published-backup.spec.ts`: `full`, `only_env` (`not_found_here`, `over_limit`), `none` (`disabled`, `publisher_unsupported`) e `unmanaged`; nenhum app aparece protegido sem backup bom recente (SC-004); app em outro servidor nunca aparece como protegido por completo (SC-007)
- [ ] T046 [US4] Lista `GET /api/v1/published-backups` inclui também os apps sem publicação gerenciada como `unmanaged` (`internal/api/published_backup_handlers.go`) e a UI (`web/src/components/PublishedBackupsPanel.ts`) mostra o selo de cobertura com o motivo e "como habilitar" (mensagens próprias por motivo, nos dois catálogos)

---

## Phase 8: Polish & Cross-Cutting

- [ ] T047 [P] Medir a memória do plano de controle durante um backup de 5 GB e com 50 apps publicados monitorados em `tests/memory/` e registrar (Princípio I, < 512 MB); ajustar o tamanho de bloco/streaming se passar
- [ ] T048 [P] Testes de regressão de modos: standalone e multi-tenant **sem apps publicados** (nada muda: tabelas vazias, job sem trabalho) e layout idêntico nos dois modos (`tests/integration/pubbackup_modes_test.go`), com `tests/integration/audit_coverage_test.go` verde
- [ ] T049 [P] Documentação: `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`, `deploy/README.md` (layout de pastas, `PUBLISHED_BACKUP_CONCURRENCY`, limite do proxy: sem `/volumes`), `README.md`; reescrever a nota "ideia futura" de `docs/historico-decisoes.md` (2026-11-04) apontando a spec 007 e registrar a limitação do gancho de deploy nativo do Coolify (R7)
- [ ] T050 `go build ./...`, `go vet ./...`, `go test ./...`, `tests/integration` (com as variáveis `GIT_CONFIG_*`), `web`: `npx tsc --noEmit && npx vitest run && node scripts/i18n-lint.mjs`, e `tests/e2e` (`--workers=1`); corrigir o que falhar e rodar a suíte inteira de novo
- [ ] T051 Atualizar o `MEMORY.md` (o que foi feito, **o que só foi validado contra fakes** de Coolify/Docker/Drive/S3/agente, pendências e armadilhas) mantendo-o abaixo de ~6 KB; commit local por mudança coerente (sem `git push`)
- [ ] T052 Validação manual com servidor real (quickstart, seção 2): rótulos reais do Coolify em app de Dockerfile e de compose (R1), restauração sem deriva nas variáveis (R3), Drive e S3 reais com a migração do layout (R6), agente da spec 005 com `workspaces/`, e se o Coolify ainda publica por push com o app acima do limite (R7); registrar o resultado e as pendências no `MEMORY.md`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Fase 1)**: sem dependências; T002, T003 e T004 em paralelo com a T001.
- **Foundational (Fase 2)**: depende da Fase 1 (T001, T002, T004). **Bloqueia todas as histórias.** Ordem: T005 → T006/T009 em paralelo → T007 → T008; T010 → T011/T012 → T013 → T014 → T015; T016 → T017 (depende de T005, T006, T007, T008, T010, T013).
- **US1 (P1)** e **US2 (P1)**: dependem da Fase 2; US2 depende de T020/T021 (formato e backup).
- **US3 (P2)**: depende de US1 e US2 (rotas e tela os usam); T032/T033 só dependem da Fase 2 e podem começar antes.
- **US5 (P2)**: depende da Fase 2 e da T032 (medição de armazenamento); **independente de US1, US2 e US3** no resto.
- **US4 (P3)**: depende de US1 (estado de cobertura) e do painel da US3.
- **Polish**: depois das histórias desejadas.

### User Story Dependencies

- US1 → US2 → US3 → US4 (cadeia do backup); US5 ao lado (só T032 de US3).

### Parallel Opportunities

- Fase 1: T002, T003, T004.
- Fase 2: T006 ‖ T009 ‖ T011 ‖ T012 depois de seus pré-requisitos.
- US1: testes T018 ‖ T019. US3: testes T029 ‖ T030 ‖ T031 e UI T036 ‖ T038. US5: T040 ‖ T041 e T044 em paralelo com T042/T043 após o contrato.
- Duas pessoas/agentes: uma na cadeia US1 → US2 → US3 → US4 e outra em US5 (após T032).

## Implementation Strategy

### MVP First (US1 + US2)

1. Fases 1 e 2 (inclui o layout e a migração, que protegem os backups de workspace já existentes).
2. US1 (backup) e US2 (restauração), validar com os testes de integração e parar para revisão: já protege os dados e permite restaurar.
3. US3 (tela, limite) e US5 (Operação) como incrementos independentes de valor; US4 fecha o aviso de cobertura.

### Incremental Delivery

Cada fase termina com um checkpoint testável; entregar após US1+US2 (proteção real), depois US3, US5 e US4. A migração do layout (T014) só roda quando `backupLayout=v1`; até lá a leitura dos dois layouts (T013) garante que nada some. Nada é publicado pela IA: a pessoa clica em **Publicar alterações** depois de validar.

## Notes

- Total de tarefas: 52 (T001–T052). Sem `git push` (só commits locais com o trailer Co-authored-by); `AGENTS.md` não é alterado.
- Itens **[validar]** do plano (R1, R3, R6, R7 e o agente) só se confirmam com servidor real na T052.
