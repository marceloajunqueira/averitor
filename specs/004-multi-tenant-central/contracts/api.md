# Contrato: API da central, da plataforma e mudanças na API do tenant

Segue as convenções existentes: JSON, erros `{ "error": { "code", "params" } }` com códigos estáveis (o texto é da SPA,
por i18n), autenticação pela sessão, guardas em `router.go`, auditoria por ação. Três grupos de rotas:

| Grupo | Onde existe | Quem acessa | Guarda |
|---|---|---|---|
| `/api/v1/central/*` | só no host da central, só no modo multi-tenant | super admin | `CentralAuth` |
| `/api/v1/platform/*` | multi-tenant: host da central; standalone: host único | super admin (multi-tenant) ou admin do tenant (standalone) | `PlatformAuth` (R4) |
| `/api/v1/*` (existentes) | hosts de tenant (e o host único no standalone) | pessoas do tenant | `Auth`, `Admin` como hoje |

Os grupos `central` e `platform` **não são montados** no host de um tenant do modo multi-tenant: a rota não existe
(`404`), nem em sessão de suporte (FR-003b). Toda ação de super admin grava em `platform_audit` com `actor_email`, e as
destrutivas exigem o campo `reason` quando indicado.

## Central (`/api/v1/central/…`)

### Sessão da central

| Método e caminho | Resposta | Observação |
|---|---|---|
| `GET /central/me` | `{ "email", "displayName", "source": "env"\|"registered" }` | `401` sem sessão; `403` se o e-mail não é super admin |
| `GET /central/login/config`, `PUT /central/login/config` | provedor OIDC da central (segredo mascarado) | só super admin; `POST /central/login/test` valida |
| rotas de login (`/central/auth/login`, `/central/auth/callback`, `/central/auth/logout`) | como `/auth/*` de hoje | endereço de retorno `{PUBLIC_URL}/central/auth/callback` |

### Tenants

| Método e caminho | Corpo / Resposta | Erros |
|---|---|---|
| `GET /central/tenants?state=&q=&page=` | `{ "items":[{ "id","slug","name","state","plan","host","admins","envsRunning","overLimit" }], "total" }` | — |
| `POST /central/tenants` | `{ "name","slug","company":{…},"planId","adminEmails":[…] }` → `201` com o tenant e os convites `[{ "email","link","expiresAt" }]` | `tenant.slug_invalid`, `tenant.slug_taken`, `tenant.slug_reserved`, `tenant.admin_required` |
| `GET /central/tenants/{id}` | tenant completo: dados da empresa, estado, plano, limites efetivos e consumo, admins, convites, hosts, IA liberada, últimas tarefas | `404` |
| `PATCH /central/tenants/{id}` | `{ "name"?, "company"? }` | — |
| `PUT /central/tenants/{id}/admins` | `{ "emails":[…] }` (lista completa) | `tenant.admin_required` |
| `POST /central/tenants/{id}/invites` | `{ "email" }` → `{ "link","expiresAt" }`; reenviar revoga o anterior | — |
| `DELETE /central/tenants/{id}/invites/{inviteId}` | `204` | — |
| `POST /central/tenants/{id}/suspend` | `{ "reason" }` → `202` (o trabalho de suspensão segue em segundo plano) | `tenant.state_invalid` |
| `POST /central/tenants/{id}/reactivate` | `202` | `tenant.state_invalid` |
| `POST /central/tenants/{id}/rename` | `{ "slug" }` → `200` com o novo host, o alias e o aviso de que o login e os webhooks precisam ser atualizados | `tenant.slug_invalid`, `tenant.slug_taken`, `tenant.slug_reserved` |
| `GET /central/tenants/{id}/removal-summary` | `{ "repos":[…], "publishedApps":[…], "connections":[…] }` (recursos externos, FR-008a) | — |
| `POST /central/tenants/{id}/remove` | `{ "confirm": "<slug>", "reason" }` → `202`; vira `removing` com `removalDueAt` | `tenant.confirm_mismatch` |
| `POST /central/tenants/{id}/cancel-removal` | `200` (volta a `suspended`) | `tenant.state_invalid` |
| `POST /central/tenants/{id}/support-session` | `{ "reason" }` → `{ "url" }` (aponta ao host do tenant com o ticket de 120 s) | `tenant.state_invalid` em tenant `removed` |
| `DELETE /central/support-sessions/{id}` | encerra a sessão de suporte | — |
| `POST /central/tenants/{id}/export` | `202 { "jobId" }`; `GET /central/exports/{jobId}` → progresso e, pronto, `GET /central/exports/{jobId}/download` | `tenant.export_failed` |

### Planos, limites e super admins

| Método e caminho | Corpo / Resposta | Erros |
|---|---|---|
| `GET/POST /central/plans`, `PATCH /central/plans/{id}`, `POST /central/plans/{id}/archive` | plano: `{ "name","memoryMB","cpus","diskMB","maxRunning","maxCreated","aiQuotaTokens","aiQuotaCostMicros" }` | `plan.name_taken`, `plan.in_use` ao arquivar sem destino |
| `PUT /central/tenants/{id}/limits` | `{ "planId", "overrides":{…} }` → limites efetivos, `overLimit` e o aviso de sobrealocação `{ "overcommit": true\|false, "allocated":{…}, "capacity":{…} }` | — |
| `GET /central/super-admins` | `[{ "email","displayName","source","createdAt" }]` | — |
| `POST /central/super-admins` | `{ "email","displayName" }` | `superadmin.invalid_email`, `superadmin.exists` |
| `DELETE /central/super-admins/{email}` | `204` | `superadmin.fixed` (origem `env`), `superadmin.last` |

### Auditoria, alertas, tarefas e configurações da central

| Método e caminho | Resposta |
|---|---|
| `GET /central/audit?tenant=&actor=&action=&from=&to=&page=` | eventos de `platform_audit` |
| `GET /central/alerts`, `POST /central/alerts/{id}/read` | `platform_alerts` |
| `GET /central/jobs` | `job_runs` por tenant (FR-044) |
| `GET/PUT /central/settings` | `platform_settings` (limiar de proteção, prazos, retenções) |

## Plataforma (`/api/v1/platform/…`), nos dois modos

| Método e caminho | Resposta | Observação |
|---|---|---|
| `GET /platform/server` | `{ "mem":{ "total","used" }, "disk":{…}, "cpu":{…}, "history":[…7 dias], "protectPercent" }` | o card do servidor, que sai da operação do tenant (FR-022, FR-023) |
| `GET /platform/environments?tenant=&sort=&order=` | `{ "items":[{ "tenantId","tenantName","appId","appName","state","memBytes","cpuMillis","diskBytes","limits":{…},"sampledAt" }], "total" }` | lê `running_envs` (R7); no standalone o filtro por tenant não existe |
| `POST /platform/environments/{appId}/stop` | `{ "reason" }` → `202` | desliga de forma ordenada, registra nas duas auditorias e alerta o admin do tenant (FR-021a) |
| `GET /platform/queue` | `{ "classes":[{ "class","limit","running","queued" }], "jobs":[{ "id","tenantId","tenantName","class","key","state","position" }] }` | a fila global sai do tenant (FR-024, FR-026) |
| `DELETE /platform/queue/{jobId}` | `{ "reason" }` → `204` | cancela só pedidos **na fila** (`queued`) |
| `GET/PATCH /platform/limits` | no standalone, limites opcionais do único tenant | no multi-tenant não existe (usar `central/tenants/{id}/limits`) |
| `GET /platform/ai/models`, `POST/PATCH/DELETE …` | modelos de IA da plataforma | só multi-tenant; segredo nunca devolvido |
| `PUT /platform/ai/models/{id}/grants` | `{ "tenantIds":[…] }` | revogar avisa o admin do tenant (FR-038) |
| `GET /platform/ai/usage?tenant=&from=&to=&group=` | agregado por tenant, app, pessoa, chave, modelo, dia | no standalone, o do único tenant |
| `GET /platform/ai/usage/export` | CSV | — |

## API do tenant: mudanças nas rotas existentes

| Rota | Mudança |
|---|---|
| `GET /api/v1/operations` | no multi-tenant: remove os blocos `server` e `queue`; lista só os ambientes do tenant (FR-023). No standalone: o bloco do servidor passa a vir de `/platform` |
| `GET /api/v1/queue` | no multi-tenant: **removida** (`404`); a posição do próprio pedido continua no `activity` de cada app |
| `GET /api/v1/me` | acrescenta `{ "mode": "standalone"\|"multi-tenant", "tenantState": "active"\|"suspended"\|…, "platform": true\|false, "support": { "by": "<nome>" }? }`; `platform` é verdadeiro no standalone para o admin |
| `GET /api/v1/usage` | **nova**, `Admin`: `{ "limits":{…}, "usage":{ "memoryMB","cpus","diskMB","running","created" }, "overLimit", "ai":{ "quota", "used", "caps":[…] } }`, somente leitura (FR-019) |
| `GET/PUT /api/v1/ai/caps` | **nova**, `Admin`: tetos de custo de IA por chave, app ou total (FR-037) |
| `GET /api/v1/ai/usage?group=&from=&to=` | **nova**, `Admin`: relatório do tenant (FR-034); `…/export` em CSV |
| `GET /api/v1/ai/keys` | chaves da plataforma aparecem com `origin: "platform"`, sem campos de segredo e sem edição |
| `GET /api/v1/audit` | cada evento ganha `viaSupport` e `supportName` ("Suporte da plataforma", FR-003b) |
| `POST /api/v1/apps`, `POST /api/v1/apps/{id}/start` | passam pelo `Guard` de admissão (R5) |
| todas as rotas de um tenant suspenso | `403 tenant.suspended` (o portal mostra "Ambiente suspenso") |

### Códigos de erro novos

| Código | Quando | `params` |
|---|---|---|
| `tenant.limit_exceeded` | admissão recusada por limite do tenant | `limit` (`memory`, `cpu`, `disk`, `running`, `created`), `current`, `max` |
| `tenant.suspended` | tenant suspenso | — |
| `server.capacity` | servidor acima do limiar de proteção | `resource` (`memory`, `disk`), `percent` |
| `workspace.hard_limit` | ambiente encerrado em 98% | `resource` |
| `ai.quota_exceeded` | cota do plano esgotada (proxy; corpo no formato da OpenAI) | `quota`, `used` |
| `ai.cap_exceeded` | teto do tenant | `scope`, `ref` |
| `ai.credential_invalid` | credencial do ambiente revogada ou vencida | — |

## Páginas da SPA (`web/src`)

| Página | Rota | Modo |
|---|---|---|
| `CentralTenantsPage`, `CentralTenantPage` | `#/central/tenants`, `#/central/tenants/{id}` | multi-tenant, host da central |
| `CentralPlansPage`, `CentralSuperAdminsPage`, `CentralAuditPage`, `CentralSettingsPage` | `#/central/…` | multi-tenant |
| `PlatformOperationsPage` (ambientes de todos, servidor, fila) | `#/central/operations` e, no standalone, `#/operations` | ambos |
| `PlatformAIPage` (modelos, concessões, consumo) | `#/central/ai` | multi-tenant (no standalone, o consumo entra em `AIKeysPage`) |
| `UsagePage` (limites e consumo do tenant) | `#/usage` | tenant |
| `SuspendedPage` | página inicial de tenant suspenso | tenant |
| `OperationsPage` (existente) | sem o card do servidor e sem o de filas no multi-tenant | tenant |

Todos os textos entram nos catálogos `pt-BR` e `en-US`; as páginas novas entram em `accessibility.spec.ts`.
