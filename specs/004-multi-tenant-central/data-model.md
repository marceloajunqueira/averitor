# Modelo de dados: Multi-Tenant com Central de Administração

**Spec**: [spec.md](spec.md) | **Pesquisa**: [research.md](research.md)

Dois níveis de armazenamento (decisão R1): a **plataforma** (`platform.db`) e **um arquivo por tenant**
(`tenants/<tenantId>/tenant.db`). O identificador do tenant é o `orgs.id` que já existe; a organização atual vira o
primeiro tenant sem trocar de identificador, o que mantém todas as chaves estrangeiras e os registros de auditoria.

Convenções (as mesmas do esquema atual): ids em `db.NewID()` (hexadecimal ordenável por tempo), instantes em RFC 3339 UTC
(`TEXT`), JSON em `TEXT`, segredos em `BLOB` cifrado. Chaves `CHECK` listam os valores permitidos.

## 1. Plataforma (`platform.db`, migrações em `internal/platformdb/migrations`)

### Instalação e configuração

| Tabela | Campos | Regras |
|---|---|---|
| `install_meta` | `key` PK, `value` | `mode` (`standalone`/`multi-tenant`), `schema_platform`, `converted_at`, `converted_by`. O modo gravado vence o `AVERITOR_MODE`; conflito impede a subida |
| `platform_settings` | `key` PK, `value` JSON | `server_protect_percent` (90), `support_idle_minutes` (30), `support_max_minutes` (240), `tenant_removal_days` (30), `alias_days` (30), `invite_hours` (72), `slug_reserve_days` (30), `ai_usage_retention_months` (12), `ai_allowed_hosts` (vazio: lista de hosts internos que o proxy de IA pode alcançar no multi-tenant), `default_limits` |
| `central_login` | `id` PK, `kind`, `config` JSON, `secret_enc` BLOB, `enabled` | no máximo um ativo; segredo cifrado com a chave `platform` |

### Tenants

| Tabela | Campos | Regras |
|---|---|---|
| `tenants` | `id` PK (= `orgs.id`), `slug` UNIQUE, `name`, `state`, `company` JSON, `plan_id` NULL, `legacy_keys` INT, `legacy_sessions` INT, `schema_version`, `suspend_reason`, `suspended_at`, `removal_requested_at`, `removal_due_at`, `created_at`, `created_by` | `state` ∈ `provisioning`, `active`, `suspended`, `removing`, `migration_failed`, `removed`. `company` guarda razão social, documento, contato e observações (FR-005). `legacy_keys=1` enquanto houver segredos cifrados com a chave mestra pura (R3); `legacy_sessions=1` mantém a chave de assinatura antiga das sessões do tenant legado, para as sessões abertas continuarem valendo (nunca é limpa) |
| `tenant_hosts` | `host` PK, `tenant_id`, `kind`, `expires_at` NULL, `created_at` | `kind` ∈ `primary`, `alias`. Um `primary` por tenant; `alias` expira (FR-010a). `host` único na instalação e diferente do host da central |
| `slug_reservations` | `slug` PK, `tenant_id`, `reserved_until` | slug de tenant removido ou renomeado fica reservado (casos extremos do spec) |
| `tenant_limits` | `tenant_id` PK, `overrides` JSON | só os ajustes; o efetivo é `plano ⊕ ajustes` calculado em código (FR-014, FR-017) |
| `tenant_invites` | `id` PK, `tenant_id`, `email`, `token_hash` UNIQUE, `expires_at`, `used_at`, `revoked_at`, `created_by`, `created_at` | uso único; reenviar revoga o anterior (FR-006a) |

Estados de um tenant:

```mermaid
stateDiagram-v2
  [*] --> provisioning: criar
  provisioning --> active: banco criado, receita padrão semeada, convite emitido
  provisioning --> provisioning: falha (retomável)
  active --> suspended: suspender
  suspended --> active: reativar
  active --> removing: remover (com confirmação)
  suspended --> removing: remover
  removing --> suspended: cancelar remoção
  removing --> removed: prazo vencido
  active --> migration_failed: migração falhou
  migration_failed --> active: migração refeita
```

`removed` mantém só a linha de `tenants` (sem dados), para a auditoria e a reserva do slug.

### Pessoas da plataforma e sessões da central

| Tabela | Campos | Regras |
|---|---|---|
| `super_admins` | `email` PK (minúsculas), `display_name`, `source`, `created_by`, `created_at`, `disabled_at` | `source` ∈ `env`, `registered`. `env` é recriado a cada subida e não pode ser removido pela central; não se remove o último (FR-002b) |
| `central_sessions` | `id` PK (hash), `email` FK, `created_at`, `expires_at`, `user_agent` | cookie próprio do host da central |
| `support_sessions` | `id` PK, `tenant_id`, `super_admin_email`, `started_at`, `last_seen_at`, `expires_at`, `ended_at`, `ended_by`, `ticket_hash`, `ticket_used_at` | o ticket vale 120 s e uma vez (R13) |

### Planos, IA da plataforma e consumo

| Tabela | Campos | Regras |
|---|---|---|
| `plans` | `id` PK, `name` UNIQUE, `memory_mb`, `cpus`, `disk_mb`, `max_running`, `max_created`, `ai_quota_tokens`, `ai_quota_cost_micros`, `archived_at` | valores `NULL` = sem limite; plano arquivado não aceita novos tenants |
| `ai_platform_keys` | `id` PK, `name` UNIQUE, `base_url`, `model`, `context_window`, `supports_images`, preços (`input`, `output`, `cache_reads`, `cache_writes` por milhão), `supports_prompt_cache`, `secret_enc` BLOB, `created_at` | o segredo nunca é devolvido (FR-035) |
| `ai_platform_grants` | `tenant_id`, `key_id`, `granted_at`, `revoked_at` | PK (`tenant_id`, `key_id`); ao conceder, cria a linha-espelho em `ai_keys` do tenant (seção 2) |
| `ai_usage_monthly` | `tenant_id`, `month` (`YYYY-MM`), `origin`, `key_id`, `tokens_in`, `tokens_out`, `tokens_cached`, `cost_micros`, `calls`, `estimated_calls` | PK (`tenant_id`, `month`, `origin`, `key_id`); `origin` ∈ `platform`, `tenant`; base da cota, dos alertas e do relatório da central |

### Operação

| Tabela | Campos | Regras |
|---|---|---|
| `running_envs` | `app_id` PK, `tenant_id`, `app_name`, `state`, `mem_bytes`, `cpu_millis`, `disk_bytes`, `mem_limit_bytes`, `cpu_limit_millis`, `disk_limit_bytes`, `sampled_at`, `stop_reason` | resumo para a tela global (R7); mantido pelo coletor |
| `server_samples` | `at`, `mem_total`, `mem_used`, `disk_total`, `disk_used`, `cpu_millis` | retenção de 7 dias (constituição) |
| `job_runs` | `tenant_id`, `job`, `last_started_at`, `last_ok_at`, `last_error`, `duration_ms` | PK (`tenant_id`, `job`); alimenta FR-044 |
| `platform_alerts` | `id` PK, `kind`, `tenant_id` NULL, `severity`, `message_key`, `params` JSON, `created_at`, `read_at` | `kind` ∈ `server_capacity`, `limits_overcommit`, `tenant_over_limit`, `migration_failed`, `ai_platform_quota`, `ai_proxy_down`, `job_failing`, `legacy_ai_keys` |
| `platform_audit` | `id` PK, `ts`, `actor_email`, `action`, `tenant_id` NULL, `target_type`, `target_id`, `reason`, `details` JSON | toda ação de super admin (FR-004), incluindo as feitas em sessão de suporte; retenção de 12 meses |

## 2. Tenant (`tenant.db`, migração `0024_tenant_mode.sql` e seguintes)

O esquema atual permanece. Mudanças:

| Tabela | Mudança | Motivo |
|---|---|---|
| `orgs` | nenhuma | a linha única do tenant continua existindo; `org_id` segue como defesa em profundidade |
| `users` | `kind TEXT NOT NULL DEFAULT 'person' CHECK (kind IN ('person','support'))`, `support_email TEXT` | usuário virtual da sessão de suporte; oculto das listas de pessoas (FR-003a) |
| `sessions` | `scope TEXT NOT NULL DEFAULT 'full' CHECK (scope IN ('full','bootstrap'))`, `support_session_id TEXT` | sessão restrita do convite (FR-006a) e vínculo com a sessão de suporte |
| `audit_log` | `via_support INTEGER NOT NULL DEFAULT 0`, `support_email TEXT NOT NULL DEFAULT ''` | a auditoria do tenant mostra "Suporte da plataforma" (FR-003b) |
| `alerts` | o `CHECK` de `kind` é recriado (padrão `-- migrate:foreign-keys-off`, como as migrações 0015 e 0017) para aceitar `tenant_limit_80`, `tenant_limit_100`, `workspace_hard_limit`, `ai_cap`, `ai_platform_quota`, `legacy_ai_key`, `tenant_suspended` | os novos avisos ao admin do tenant (FR-019a, FR-020a, FR-036) |
| `workspaces` | `stop_reason TEXT NOT NULL DEFAULT ''`, `stopped_at TEXT` | o ambiente encerrado pelo limite rígido não religa sozinho (FR-020b) |
| `ai_keys` | `origin TEXT NOT NULL DEFAULT 'own' CHECK (origin IN ('own','platform'))`, `platform_key_id TEXT`; `api_key_enc` passa a aceitar vazio para `origin='platform'` | a chave da plataforma aparece ao tenant como uma chave comum, sem segredo (FR-035) |
| `ai_credentials` | **nova**: `token_hash` PK, `app_id`, `workspace_id`, `ai_key_id`, `created_at`, `expires_at`, `revoked_at` | credencial do ambiente no lugar da chave real (FR-032) |
| `ai_usage_events` | **nova**: `id` PK, `at`, `app_id`, `user_id` NULL, `ai_key_id`, `model`, `tokens_in`, `tokens_out`, `tokens_cached`, `cost_micros`, `estimated`, `status`, `latency_ms` | consumo detalhado (FR-033); índices por `at` e por (`app_id`, `at`) |
| `ai_caps` | **nova**: `id` PK, `scope` (`total`/`key`/`app`), `ref_id`, `cost_micros_limit`, `action` (`alert`/`block`), `period_key`, `notified_80_at`, `notified_100_at` | teto do tenant (FR-037) |

Chaves cifradas que o inventário de exportação conhece (R12): `ai_keys.api_key_enc`, `connections.credentials_enc`,
`git_tokens.*_enc`, as chaves de implantação (`provisioning`) e os valores secretos de ambiente de apps. Um teste de
migração falha se uma coluna `*_enc` nova não estiver no inventário.

## 3. Em memória (sem tabela)

| Estrutura | Onde | Conteúdo |
|---|---|---|
| Fila global | `jobs.Queue` | trabalho com `tenantID`, classe, chave, estado, posição; rodízio por tenant (R6) |
| Reservas de admissão | `tenantlimits.Guard` | app, memória e CPU reservados por 5 min por tenant (R5) |
| Cache de hosts | `platform.HostIndex` | `host → tenant, kind, estado`; invalidado a cada mudança |
| Cache de bancos | `db.Pool` | LRU de até `TENANT_DB_OPEN` tenants abertos, fechamento após 5 min ocioso |
| Contadores de IA | `aiproxy.Meter` | consumo do mês por tenant e chave, gravado a cada 10 s; zerado na virada do mês |

## 4. Relações

```mermaid
erDiagram
  PLANS ||--o{ TENANTS : "atribuído"
  TENANTS ||--o{ TENANT_HOSTS : "endereços"
  TENANTS ||--o| TENANT_LIMITS : "ajustes"
  TENANTS ||--o{ TENANT_INVITES : "convites"
  TENANTS ||--o{ SUPPORT_SESSIONS : "suporte"
  SUPER_ADMINS ||--o{ SUPPORT_SESSIONS : "abre"
  TENANTS ||--o{ AI_PLATFORM_GRANTS : "recebe"
  AI_PLATFORM_KEYS ||--o{ AI_PLATFORM_GRANTS : "liberada"
  TENANTS ||--o{ AI_USAGE_MONTHLY : "consumo"
  TENANTS ||--o{ RUNNING_ENVS : "ambientes ligados"
  TENANTS ||--|| TENANT_DB : "um arquivo"
  TENANT_DB ||--o{ AI_KEYS : "chaves"
  AI_KEYS ||--o{ AI_CREDENTIALS : "credenciais"
  AI_KEYS ||--o{ AI_USAGE_EVENTS : "uso"
```

## 5. Validações que vêm do spec

| Regra | Onde é aplicada |
|---|---|
| Slug: 3 a 40 caracteres, `[a-z0-9-]`, começa e termina com letra ou dígito, fora da lista reservada (`www`, `admin`, `api`, `central`, o host da central), livre e fora de `slug_reservations` | `platform.Tenants.Create`/`Rename` e a tela (FR-010) |
| Um tenant sempre tem ao menos um admin | `platform.Tenants.SetAdmins`, e `users` do tenant (FR-006) |
| Não remover o último super admin nem um `env` | `platform.SuperAdmins` (FR-002b) |
| E-mails da lista fixa válidos; lista vazia recusa a subida no multi-tenant | `config.Load` (casos extremos) |
| Limite novo abaixo do uso atual é aceito e marca `over_limit` | `tenantlimits.Guard` (FR-018) |
| Soma dos limites acima da capacidade do servidor gera aviso, não bloqueio | `tenantlimits` (FR-020) |
| Importação só em instalação standalone vazia | `tenantexport.Import` (FR-041h) |
