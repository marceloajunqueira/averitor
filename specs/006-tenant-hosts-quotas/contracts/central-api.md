# Contrato: rotas da central e da operação do tenant (spec 006)

Prefixos: `/api/v1/central/…` exige super admin (`CentralAuth`); `/api/v1/platform/…` é a operação global (já existe; `CentralAuth` no multi-tenant,
`Platform` no standalone); `/api/v1/operations` é a operação do tenant (admin do tenant). Erros seguem `apierr`: `{ "error": { "code": "...", "params": {...} } }`
com mensagem pelo catálogo de idiomas. Datas em RFC 3339, tamanhos em bytes, CPU em milésimos de núcleo.

## Tipos comuns

```jsonc
// Limits: todo campo é opcional; ausente/null = sem limite
{ "memoryMb": 4096, "cpuMillis": 4000, "diskMb": 20480, "maxRunning": 3, "maxCreated": 10 }

// UsageItem (um por limite)
{ "used": 2048, "limit": 4096, "available": 2048, "band": 0 }   // band: 0, 80 ou 100; limit null = sem limite

// TenantUsage
{
  "memory":  { "used": 2147483648, "limit": 4294967296, "band": 0 },   // reservado (bytes)
  "cpu":     { "used": 2000, "limit": 4000, "band": 0 },               // reservado (milésimos)
  "disk":    { "used": 5368709120, "limit": 21474836480, "band": 0 }, // medido (bytes)
  "running": { "used": 2, "limit": 3, "band": 0 },
  "created": { "used": 4, "limit": 10, "band": 0 },
  "real":    { "memBytes": 1288490188, "cpuMillis": 640 },             // uso real dos ligados (informativo)
  "overLimit": false,
  "measuredAt": "2026-10-27T14:00:00Z"                                  // "" = medindo
}

// TenantMove
{
  "id": "…", "tenantId": "…", "from": "<hostId>", "to": "<hostId>",
  "state": "queued|stopping|copying|awaiting_cleanup|done|failed|canceled",
  "position": 2,                       // só em queued: 1 = próxima
  "appsTotal": 3, "appsDone": 1, "bytesTotal": 12345, "bytesCopied": 6000,
  "apps": [{ "appId": "…", "appName": "…", "from": "<hostId onde o app está>", "state": "pending|copying|copied|switched|failed|canceled", "bytes": 1234 }],
  "error": "", "queuedAt": "…", "startedAt": "…", "finishedAt": "…"
}
```

## Tenants (alterações)

### `GET /api/v1/central/tenants?state=&q=&sort=`

Cada item de `items` ganha (aditivo):

```jsonc
{ "…": "campos atuais",
  "hostId": "local", "hostName": "Servidor local",         // só no multi-tenant
  "usage": { /* TenantUsage */ },
  "move": { "id": "…", "state": "copying", "bytesCopied": 1, "bytesTotal": 2 }   // omitido sem movimentação ativa
}
```
`sort`: `name` (padrão), `memory`, `cpu`, `disk` (maior consumo primeiro, a partir de `usage`).

### `POST /api/v1/central/tenants`

Corpo (campos novos opcionais): `{ …atuais, "hostId": "<id>", "limits": { /* Limits */ } }`.
- Com mais de um servidor ativo e sem `hostId`: usa o de maior folga (o formulário o sugere); com só o local, ignora o campo.
- `hostId` que não esteja `available` (ou seja o local): `400 tenant.host_invalid`.
- `limits` inválidos (≤ 0): `400 tenant.limit_invalid`.

### `GET /api/v1/central/tenants/{id}`

`TenantDetail` ganha `hostId`, `hostName`, `usage`, `limits` (os valores definidos), `move` (a movimentação ativa ou a última), `moveHistory` (últimas 5) e `misplaced` (apps cujo ambiente está fora do servidor do tenant, `[{ appId, appName, hostId, hostName }]`, vazio na maioria dos casos).

## Cota

### `GET /api/v1/central/tenants/{id}/limits` → `{ "limits": Limits, "usage": TenantUsage }`

### `PUT /api/v1/central/tenants/{id}/limits`

Corpo `{ "limits": Limits }` (substitui; campo ausente/null remove o limite). Resposta:
`{ "limits": Limits, "usage": TenantUsage, "overLimit": false, "overcommit": { "hostId": "…", "hostName": "…", "committedBytes": 1, "capacityBytes": 2 } | null }`.
`overcommit` avisa, sem impedir, que a soma das cotas de memória dos tenants do servidor passa da capacidade dele (FR-026). Audita `tenant.limits`.

### Recusas de ligar e criar (para quem usa o produto)

`409 tenant.limit.{memory|cpu|disk|running|created}` com `params: { "limit": "memory", "current": 3221225472, "max": 4294967296, "needs": 2147483648 }`;
`409 tenant.moving` (tenant em manutenção). O editor e a criação de app mostram a mensagem do catálogo; nenhum nome de servidor aparece.

## Mover o tenant

| Rota | Efeito |
|------|--------|
| `GET /api/v1/central/tenants/{id}/move/preview?to={hostId}` | Resumo sem alterar nada |
| `POST /api/v1/central/tenants/{id}/move` | Corpo `{ "to": "<hostId>", "confirm": true }`; enfileira |
| `GET /api/v1/central/tenants/{id}/move` | A movimentação ativa ou a última (`404` se nunca houve) |
| `GET /api/v1/central/moves` | Fila e ativa de toda a central (`items: TenantMove[]`) |
| `POST /api/v1/central/tenants/{id}/move/cancel` | Cancela `queued`, `stopping` ou `copying` |
| `POST /api/v1/central/tenants/{id}/move/confirm-cleanup` | Apaga as cópias antigas (`awaiting_cleanup` → `done`) |
| `POST /api/v1/central/tenants/{id}/server` | Reatribui o servidor de um tenant cujo servidor está `lost` (sem cópia); corpo `{ "to": "<hostId>", "confirm": "<slug>" }` |

`preview` devolve:
```jsonc
{
  "from": { "id": "…", "name": "…" }, "to": { "id": "…", "name": "…" },
  "apps": 3, "running": 1, "dataBytes": 1, "backupBytes": 2, "needBytes": 3,
  "misplaced": [{ "appId": "…", "appName": "…", "hostId": "…" }],   // apps hoje fora do servidor do tenant; serão copiados de onde estão
  "destFreeBytes": 9, "destAfterBytes": 6,            // espaço livre dentro do limite de segurança, já descontando a fila
  "position": 1,                                       // 1 = começa agora
  "ok": true, "reason": ""                             // reason: disk, same_host, dest_state, active_move, tenant_state, agent_outdated
}
```
Recusas: `409 tenant.move_refused` com `params.reason`; `404` tenant inexistente; `409 tenant.moving` ao pedir de novo.
`POST …/move` repete as validações do `preview` (não confia nele). Audita `tenant.move.start|cancel|done|cleanup|fail` e `tenant.server.reassign`.

Efeitos observáveis: ao entrar em `queued`/`stopping`/`copying`, `409 tenant.moving` em ligar, criar, suspender e remover (FR-005, FR-009b). Em `awaiting_cleanup`,
o tenant já funciona no destino, todos os ambientes desligados.

## Operação da central

### `GET /api/v1/central/operations?tenant=&host=&sort=mem|cpu|disk|tenant&order=asc|desc`

```jsonc
{
  "servers": [{
    "id": "local", "name": "Servidor local", "kind": "local|remote", "state": "available|draining|disabled|lost|unavailable",
    "memory": { "total": 1, "used": 1, "reserved": 1, "limitPct": 90 },
    "cpu":    { "cores": 4, "percent": 12.5 },                    // cores 0 = agente antigo (a tela mostra "—")
    "disk":   { "total": 1, "used": 1, "reserved": 1, "limitPct": 90 },
    "running": 3, "tenants": 2, "protecting": false
  }],
  "tenants": [{ "id": "…", "slug": "…", "name": "…", "state": "active", "hostId": "…", "hostName": "…", "usage": { /* TenantUsage */ } }],
  "refreshSeconds": 30
}
```
`GET /api/v1/central/operations/servers/{id}/history?hours=24` → `{ "samples": [{ "ts": "…", "memUsed": 1, "memTotal": 2, "diskUsed": 1, "diskTotal": 2, "cpuPercent": 10 }] }` (`hours` 1–24).

### `GET /api/v1/platform/environments` (alterado, aditivo)

Cada item ganha `hostId` e `hostName`; filtros novos `host=`. `POST /api/v1/platform/environments/{appId}/stop` não muda (motivo obrigatório, auditoria
nas duas pontas, alerta ao admin do tenant).

## Servidores (alterações)

- `POST /api/v1/platform/hosts` e `PATCH /api/v1/platform/hosts/{id}`: campo opcional `allowedOrigins` (`["203.0.113.10", "10.0.0.0/24"]`); inválido → `400 host.bad_origin`.
  A resposta de criação traz em `install.env` o `AGENT_ALLOW_CIDR` quando houver valor.
- `GET /api/v1/platform/hosts`: cada servidor ganha `cpus`, `cpuPercent`, `tenants` (quantidade vinculada) e, no multi-tenant, `tenantList: [{ id, name, apps, running }]`.
- Remover um servidor com tenants vinculados: `409 host.has_tenants` (além do `host.has_environments`).
- Multi-tenant: `GET /platform/hosts/{id}/environments`, `POST /platform/environments/{appId}/move*` e `GET|PUT /platform/tenants/{id}/hosts` → `409 host.per_tenant_only`.

## Operação do tenant (alterada)

`GET /api/v1/operations` (admin do tenant). **Multi-tenant**: a resposta **omite** `server` e traz:

```jsonc
{ "running": 1, "max": 20, "workspaces": [ … ],
  "quota": { "hasLimits": true, "usage": { /* TenantUsage */ } } }
```
`hasLimits=false` quando não há nenhum limite (o card mostra o consumo e "sem limite"). **Standalone**: idêntica à atual (com `server`, sem `quota`).
`GET /api/v1/queue` e `GET /api/v1/operations/history` não mudam.

## Compatibilidade

Todos os campos novos são aditivos. Um cliente antigo ignora `usage`, `hostId` e `quota`; um servidor antigo não responde às rotas novas e a tela nova
trata `404` como "recurso indisponível nesta versão".
