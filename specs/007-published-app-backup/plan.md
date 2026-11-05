# Implementation Plan: Backup dos apps publicados (volumes persistentes e variáveis)

**Branch**: `007-published-app-backup` | **Date**: 2026-11-04 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/007-published-app-backup/spec.md`

## Summary

Os backups de hoje cobrem o ambiente de edição (`internal/backups`) e o próprio Averitor (`internal/instancebackup`); o que o app
publicado grava em produção (volumes do Coolify) e as variáveis do destino não são copiados. Esta funcionalidade acrescenta um terceiro
tipo de backup, **aditivo**, que reaproveita o destino, a agenda, a retenção, os alertas e a cifra que já existem. Abordagem
(detalhes em [research.md](research.md)):

- **Acesso aos volumes sem configuração (R1/R2)**: o Averitor já sobe contêineres auxiliares efêmeros pelo `docker-socket-proxy`
  (`runHelperWith`, usado nos backups de workspace). Para o app publicado, ele **acha os contêineres do app no mesmo daemon Docker** pelos
  rótulos do Coolify, lê os `Mounts` (inspeção de contêiner, permitida pelo proxy) e roda um auxiliar com cada volume em **somente
  leitura**. Se o app não é encontrado nesse daemon, o destino está em outro servidor: cobertura "só variáveis" (decisão do spec). Nenhum
  acesso manual a pastas, nem liberar o `/volumes` do proxy.
- **Variáveis (R3)**: `Publisher.ListEnv` (já existe) no backup e `SyncEnv` + `Stop`/`Start` na restauração; espelho exato (remove o que
  não estava no backup).
- **Arquivo do backup (R4)**: um único `.tar.gz.enc` por app e instante, no formato cifrado em blocos AES-GCM do `instancebackup`
  (`crypt.go`, extraído para um pacote comum), com `manifest.json` (volumes por **caminho de montagem**, tamanhos, sha256), `env.json`
  e `volumes/<n>.tar`. Streaming, temporário em disco, sem carregar nada na memória.
- **Pastas no destino (R5/R6)**: `offsite.Scoped` aninhado (`<slug do tenant>/` → `apps/` | `workspaces/`); `averitor-instance` fica na
  raiz. Os backups de workspace existentes passam ao novo layout por **migração idempotente** (Drive: mover pasta; S3: cópia no servidor +
  apagar; local: renomear), com leitura do layout antigo enquanto a migração não termina.
- **Limite de volumes (R7)**: medição (`du`) em auxiliar a cada ciclo e antes de ligar/reiniciar/republicar; recusa pelas ações do
  Averitor (`publications`, `appenv`, gancho do Averitor, suspensão/retomada de tenant); **não** derruba o app em execução. Padrão
  global 5 GB, exceção por tenant (`platform.db`) e por app (banco do tenant).
- **Monitoramento na Operação (R12)**: capacidade opcional `UsageSource` + segundo laço do `metrics.Collector` (`scope='published'`), `publishedApps` em `GET /api/v1/operations` e série em `/operations/history`; armazenamento vem da medição `du` do limite. Mesma cobertura de servidor (só o mesmo servidor), sem processo novo.
- **Permissões e UI (R8)**: tudo `g.Admin`; painel "Apps publicados" na tela Governança → Backups, e aba/linha de limites na central.

Instalações sem apps publicados, ou sem Coolify, não mudam: tabelas novas ficam vazias e o job não encontra apps. Standalone e multi-tenant
usam o mesmo código.

## Technical Context

**Language/Version**: Go (módulo atual, `go.mod`), frontend TypeScript/Preact em `web/` (embutido).

**Primary Dependencies**: nenhuma nova. Reaproveita `internal/offsite` (Drive/S3/Scope/Fan), `internal/instancebackup` (cifra), `internal/runtime/docker` (auxiliar), `internal/providers` (Publisher), `internal/jobs`, `internal/alerts`, `internal/audit`.

**Storage**: SQLite por tenant (migração `0029_published_backups.sql`) e `platform.db` (migração `0008`); arquivos no destino (pasta do servidor, Drive, S3/B2/R2).

**Testing**: `go test` (unidade + `tests/integration` com fakes de Drive/S3/Docker/Coolify, como nos backups atuais); `vitest` + `i18n-lint` no web; Playwright em `tests/e2e`. Validação com Coolify e Docker reais: manual (T de validação) — **o que só foi testado contra fakes será dito explicitamente**.

**Target Platform**: Linux, Averitor no mesmo servidor do Coolify (compose do `deploy/`), `docker-socket-proxy` com `CONTAINERS=1` e `POST=1`.

**Project Type**: web-service (Go) com frontend embutido.

**Performance Goals**: backup não pausa o app (SC-006); recusa por limite em até 5 s (SC-008); consumo atualizado na Operação em até 2 min (SC-010); no máximo um backup/restauração por app e `PUBLISHED_BACKUP_CONCURRENCY` (padrão 1) auxiliares simultâneos.

**Constraints**: plano de controle < 512 MB (Princípio I): fluxo em streaming, sem processo residente novo; auxiliares são efêmeros (nice 19), com prazo de 45 min como os atuais.

**Scale/Scope**: referência da constituição (500 apps, 20 tenants); backup diário na hora configurada, apps em série por tenant.

## Constitution Check

*GATE: passa antes da pesquisa; reavaliado depois do desenho — sem violações.*

| Princípio | Avaliação |
|---|---|
| I. Leveza | Monitoramento reaproveita o coletor existente (1 chamada de stats por contêiner por tick; medir com 50 apps publicados). Sem dependência nem processo residente novos. Cópia em streaming (cifra em blocos, tar em arquivo temporário), auxiliar efêmero. Medir memória durante um backup de 5 GB antes da entrega (`tests/memory`). **Passa.** |
| II. Simplicidade | Tela só de admin; textos no catálogo i18n (pt-BR e en-US); lista (não campo livre) para app e backup; sem termos técnicos ("volume" aparece como "dados do app"). **Passa.** |
| III. Provisionamento idempotente | Backup, envio e restauração registram estado (pendente/em andamento/concluída/falhou) e retomam: temporário `.tmp` renomeado no fim; envio refeito com o mesmo nome; migração de pastas idempotente. **Passa.** |
| IV. Desacoplamento | Variáveis passam pelo contrato `Publisher` (nenhuma regra Coolify no serviço); a descoberta de volumes é uma capacidade **opcional** do destino (`providers.VolumeSource`), implementada pelo adaptador Coolify. O Averitor **não entra no caminho de dados** do app: o auxiliar só lê. Apps seguem no ar com o Averitor parado. **Passa.** |
| V. Segurança | Backup cifrado (chave **por tenant** derivada da chave mestra por HKDF, `secrets.Keyring`; não a chave da plataforma do `instancebackup`); admin-only; auditoria de backup/restauração/limite; nome de arquivo e caminho de montagem validados (anti path traversal no tar); auxiliar sem rede e `:ro`. **Passa.** |
| VI. Trabalho nunca se perde | Restauração só depois de guardar `pre-restore` (somente local, como nos backups de app); extração em pasta temporária e troca no fim; nenhum backup é apagado ao excluir o app. **Passa.** |
| VII. Multi-tenant | Mesmo código e dados nos dois modos; pasta do tenant por slug; segredos cifrados com a chave do tenant (`secrets`). **Passa.** |

**Pós-desenho**: o bloqueio por limite (FR-022) só alcança ações que passam pelo Averitor; o **gancho de deploy nativo do Coolify** (push no Git) não passa por ele (Princípio IV) e segue funcionando. Registrado em [research.md](research.md) R7 como limitação aceita e item de validação; não é violação.

## Project Structure

### Documentation (this feature)

```text
specs/007-published-app-backup/
├── plan.md              # este arquivo
├── research.md          # Fase 0
├── data-model.md        # Fase 1
├── quickstart.md        # Fase 1
├── contracts/
│   ├── api.md           # rotas do Averitor
│   └── volume-source.md # capacidade opcional do Publisher
├── checklists/requirements.md
└── tasks.md             # /speckit-tasks (não criado aqui)
```

### Source Code (repository root)

```text
internal/
├── providers/
│   ├── types.go                          # + VolumeSource (opcional), Mount
│   └── publisher/coolify/volumes.go      # rótulos + inspeção -> []Mount (novo)
├── runtime/docker/
│   ├── published.go                      # achar contêineres, auxiliar tar/du/restore de volume (novo)
│   └── backup.go                         # LocalBackupDir passa a <DataDir>/backups/workspaces/<appID> (sem pasta de tenant)
├── agentwire/wire.go                     # sem mudança: o protocolo central↔agente é o mesmo (agente antigo continua compatível)
├── pubbackup/                            # novo pacote
│   ├── service.go                        # Backup, Restore, Overview, RunDaily, limite
│   ├── archive.go                        # manifesto + tar + cifra (usa internal/backupcrypt)
│   ├── limit.go                          # EffectiveLimit, Measure e Check (Fase 2)
│   ├── gate.go                           # Gate real (recusa ligar/reiniciar/republicar pelo Averitor)
│   ├── restore.go                        # Plan (dryRun) e Restore
│   ├── repo.go                           # published_backup_state, settings por app e published_backup_runs (histórico de 90 dias)
│   └── usage.go                          # amostras de consumo e faixas 80/100% (R12)
├── backupcrypt/                          # cifra em blocos extraída de instancebackup/crypt.go
├── offsite/
│   ├── layout.go                         # Sections: Apps, Workspaces; nomes reservados
│   ├── migrate.go                        # migração do layout antigo (Drive/S3/local)
│   └── s3.go, gdrive.go                  # + Move/Copy (server-side) para a migração
├── backups/                              # workspaces passam a usar offsite.Section(Workspaces)
├── instancebackup/                       # TenantStandard: pasta do slug; raiz do Averitor inalterada
├── publications/, appenv/, tenantlife/   # chamam pubbackup.Gate antes de Deploy/Restart/Start
├── api/published_backup_handlers.go      # rotas (novo)
├── settings/                             # VolumeLimitBytes padrão (standalone)
├── metrics/collector.go                  # + laço de apps publicados (UsageSource)
├── api/operations_handlers.go            # + publishedApps e history?scope=published
├── db/migrations/0029_published_backups.sql   # inclui recriar metrics_samples com scope 'published'
└── platformdb/migrations/0008_volume_limits.sql
web/src/                                   # painel "Apps publicados" em Backups; limites na central; api/operations-published-types.ts
tests/
├── integration/pubbackup_test.go         # fakes de Coolify/Docker/Drive/S3
├── e2e/published-backup-panel.spec.ts    # + -ops.spec.ts e -coverage.spec.ts
└── memory/                               # medição durante backup grande
```

**Structure Decision**: pacote próprio `pubbackup` (o ciclo de vida difere de `backups`, que é por pasta de dados e para o ambiente de edição) que **reaproveita** destino, agenda e retenção por interfaces já existentes (`Remotes`, `DefaultDestination`, `settings`), em vez de ampliar `backups.Service`. A descoberta de volumes fica atrás de uma capacidade opcional do `Publisher`, para outros destinos (Princípio IV).

## Complexity Tracking

| Item | Por que é necessário | Alternativa mais simples rejeitada |
|---|---|---|
| Pacote `backupcrypt` extraído de `instancebackup` | Dois formatos cifrados iguais não devem divergir | Copiar `crypt.go` (duplica código de segurança) |
| Migração de layout dos backups de workspace | FR-027: nada pode sumir; o layout novo vale também para o que já existe | Aplicar o layout só aos novos (esconde backups antigos / dois layouts permanentes) |
| Leitura do layout antigo durante a migração | A migração pode levar horas num destino lento e ser interrompida | Bloquear backups até migrar (derruba a proteção) |

Sem dependência nova, serviço auxiliar ou processo residente.
