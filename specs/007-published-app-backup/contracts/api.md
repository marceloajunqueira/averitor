# Contrato: API do backup de apps publicados

Padrões herdados de [006 central-api](../../006-tenant-hosts-quotas/contracts/central-api.md): erros `{ "error": { "code", "params" } }` (mensagem
pelo catálogo i18n), datas RFC 3339, tamanhos em bytes. **Tudo é restrito a administrador** (FR-016): rotas do tenant com `g.Admin`
(nunca `AppManager`); rotas de limite com `CentralAuth` no multi-tenant e `g.Admin` no standalone (onde o admin acumula o perfil super admin).

## Tipos

```jsonc
// PublishedApp (uma linha da tela)
{
  "appId": "…", "appName": "…", "areaName": "…",
  "enabled": true,
  "coverage": "full|only_env|none|unmanaged",
  "coverageReason": "|not_found_here|over_limit|no_volumes_access|disabled|publisher_unsupported",
  "lastOkAt": "…", "lastError": "", "lastErrorAt": "",
  "volumesBytes": 1073741824, "limitBytes": 5368709120, "limitSource": "default|tenant|app",
  "overLimit": false,
  "busy": "|backup|restore", "step": "measuring|volume|env|encrypting|uploading", "done": 0, "total": 0,
  "destination": "Averitor Padrão, S3 do financeiro", "storage": "local|external|both",
  "backups": [{ "name": "20261104T030000Z-auto.avpub", "kind": "auto|manual|pre-restore", "at": "…", "bytes": 123, "local": true, "external": true }]
}
```

## Rotas do tenant (admin)

| Rota | O que faz | Erros |
|---|---|---|
| `GET /api/v1/published-backups` | Lista `PublishedApp[]` de todos os apps do tenant com publicação gerenciada, mais `unmanaged` para os demais (FR-012/013) | — |
| `GET /api/v1/apps/{id}/published-backups` | Um app: situação + lista de backups + `runs` (histórico de 90 dias: `kind`, `status`, `startedAt`, `finishedAt`, `bytes`, `error`) | `404 app.not_found` |
| `POST /api/v1/apps/{id}/published-backups` | Backup agora (202; segue em segundo plano) | `409 backup.busy`, `409 published_backup.disabled`, `422 published_backup.unsupported`, `422 published_backup.no_space` |
| `PUT /api/v1/apps/{id}/published-backups/settings` | `{ "enabled": bool }` | `404` |
| `POST /api/v1/apps/{id}/published-backups/{name}/restore` | Restaura (202). Corpo `{ "confirm": true, "dryRun": false }`; com `dryRun:true` devolve o plano **sem alterar nada** | `409 backup.busy`, `422 restore.volume_limit_exceeded`, `422 restore.mounts_missing` (lista os caminhos), `400 confirm_required` |
| `DELETE /api/v1/apps/{id}/published-backups/{name}` | Apaga o backup (local e externo) | `409 backup.busy`, `404` |
| `POST /api/v1/backups/migrate-layout` | Inicia a migração do layout antigo dos backups de workspace (idempotente, retomável); devolve a situação por destino | `409 backup.busy` |
| `GET /api/v1/apps/{id}/published-backups/{name}/download` | Baixa o `.avpub` cifrado (só local) | `404` |

`dryRun` devolve `{ "mounts": [{ "mount", "bytes", "match": "ok|missing" }], "envAdd": ["A"], "envChange": ["B"], "envRemove": ["C"], "overLimit": false }`
(nomes de variáveis apenas; **valores nunca** são devolvidos, FR-006). Serve à tela de confirmação (FR-008, caso de borda das variáveis).

## Rotas de limite

| Rota | Quem | O que faz |
|---|---|---|
| `GET /api/v1/volume-limits` | admin do tenant | Só leitura: `{ "defaultBytes", "tenantBytes|null", "effectiveBytes", "contact": "texto de a quem pedir" }` (`contact` = `volumeLimitContact`, até 200 caracteres) |
| `PUT /api/v1/volume-limits` | standalone: `g.Admin`; multi-tenant: **403 `volume_limit.central_only`** | `{ "defaultBytes": n, "contact": "…" }` |
| `PUT /api/v1/apps/{id}/volume-limit` | idem | `{ "limitBytes": n | null }` (exceção por app; null remove) |
| `GET /api/v1/central/volume-limits` | super admin | `{ "defaultBytes", "tenants": [{ "tenantId", "name", "limitBytes|null", "usedBytes" }] }` |
| `PUT /api/v1/central/volume-limits/default` | super admin | `{ "bytes": n, "contact": "…" }` |
| `PUT /api/v1/central/tenants/{id}/volume-limit` | super admin | `{ "bytes": n | null }` |
| `PUT /api/v1/central/tenants/{id}/apps/{appId}/volume-limit` | super admin | exceção por app, gravada no banco do tenant |

Validação: `bytes` entre 100 MB e 2 TB (`400 volume_limit.invalid`). Toda alteração gera `audit` (`volume_limit.set`, autor, valor antigo e novo).

## Efeito do limite nas rotas existentes

`POST /api/v1/apps/{id}/publication/deploy|restart|rollback|unpin`, o reinício por mudança de variáveis (`appenv`), o gancho de deploy do Averitor e
a retomada de tenant passam por `pubbackup.Gate`; acima do limite respondem:

```jsonc
422 { "error": { "code": "volume_limit_exceeded",
  "params": { "usedBytes": 6442450944, "limitBytes": 5368709120, "contact": "…" } } }
```
Dentro de 5 s (SC-008). `Stop` e `GET` nunca são bloqueados. O app em execução permanece no ar.

## Operações (alteração aditiva, FR-028 a FR-031)

`GET /api/v1/operations` (admin) ganha `publishedApps` (vazio quando não há apps publicados gerenciados):

```jsonc
"publishedApps": [{
  "appId": "…", "appName": "…", "areaName": "…",
  "state": "running|stopped|unknown",
  "monitoring": "ok|unavailable", "monitoringReason": "|not_found_here|publisher_unsupported",
  "memBytes": 268435456, "cpuMillis": 120,                 // 0 quando parado ou sem monitoramento
  "storageBytes": 1073741824, "storageMeasuredAt": "…",
  "storageLimitBytes": 5368709120, "storageBand": 0         // 0, 80 ou 100
}]
```

`GET /api/v1/operations/history?scope=published&appId=…` devolve a série de 7 dias (`ts`, `memBytes`, `cpuMillis`, `diskBytes`), no formato
que a rota já usa para ambientes. No multi-tenant a resposta continua sem `server` (spec 006, FR-019). Sem novas rotas de escrita.

## Alertas e auditoria

Alertas (`internal/alerts`, mesmo canal dos backups): `published_backup.failed`, `published_backup.over_limit` (também ao cruzar 100% do armazenamento na Operação), `published_backup.no_coverage`.
Auditoria: `published_backup.run|restore|delete|toggle`, `volume_limit.set`, com autor e app (sem valores de variáveis).
