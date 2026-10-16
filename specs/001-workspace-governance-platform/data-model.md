# Modelo de Dados: Plataforma de Governança de Workspaces (Averitor)

Todas as tabelas de negócio têm `org_id` (FR-032). IDs são UUID/ULID em texto. Datas em UTC. Segredos ficam em colunas
`*_enc` (AES-256-GCM); a API nunca as devolve. Nomes abaixo são lógicos; o esquema físico é definido nas migrações.

## Entidades

### Organização (`orgs`)
- `id`, `name`, `created_at`
- Configurações por organização (`org_settings`, uma linha por chave): `brand.name`, `brand.logo` (referência a blob),
  `brand.colors`, `brand.texts`, `locale` (padrão `pt-BR`), `apps.domain_suffix`, `auth.allowed_email_domains`,
  `ai.base_url`, `ai.model_id`, `ai.api_key_enc`, `ai.model_info` (janela de contexto, suporte a imagens),
  `limits.max_running`, `ttl.hours`, `window.idle_minutes`, `lock.grace_minutes`, `audit.retention_months`,
  `metrics.retention_days`.
- Regra: uma única organização é semeada na instalação (v1).

### Usuário (`users`)
- `id`, `org_id`, `email` (único por organização), `name`, `role` (`admin` | `user`), `created_at`, `last_login_at`
- Criado no primeiro login com `role=user` e sem áreas; o primeiro admin vem de `AVERITOR_BOOTSTRAP_ADMIN_EMAIL`.
- Regra: o último admin não pode ser rebaixado (FR-015c).

### Área (`areas`) e Participação (`area_members`)
- `areas`: `id`, `org_id`, `name`, `slug` (único), `created_at`
- `area_members`: `area_id`, `user_id`, `created_at`
- `area_mirrors`: `area_id`, `provider_connection_id`, `remote_org`, `remote_team_id` (só Gitea; criado no primeiro app da área
  nesse provedor)
- Regra: excluir uma área com apps é bloqueado (FR-028a).

### Pasta (`folders`)
- `id`, `org_id`, `area_id`, `name`

### Conexão (`connections`)
- `id`, `org_id`, `kind` (`repo` | `publisher` | `identity`), `provider` (`gitea` | `github` | `coolify` | `oidc`),
  `name`, `config` (JSON sem segredos: URLs, organização, sufixos), `credentials_enc`, `last_tested_at`, `last_test_ok`

### Receita (`recipes`) e Versão (`recipe_versions`)
- `recipes`: `id`, `org_id`, `name`, `archived` (não usado na v1: a exclusão é bloqueada), `created_at`
- `recipe_versions`: `id`, `recipe_id`, `version` (inteiro crescente), `repo_connection_id`, `publisher_connection_id`,
  `agents_md`, `initial_files` (lista de caminhos e conteúdos: estrutura inicial), `editor_config` (idioma, tema,
  extensões, itens ocultos), `approval_policy` (`safe` padrão | `full`, mais listas permitidas/negadas),
  `resources` (memória, CPU, disco), `image` (imagem do editor; padrão `averitor-workspace`), `start_command`, `preview_port`,
  `stack`, `prompt_profile`, `prompt_workflow` (blocos de instruções, ver [`docs/recipe-prompts.md`](../../docs/recipe-prompts.md);
  vazios, a versão usa só o `agents_md`), `created_at`
- `recipe_areas`: `recipe_id`, `area_id` (disponibilização por área)
- Regras: exclusão bloqueada enquanto houver apps usando a Receita (FR-009a); a atualização de um app existente altera só
  instruções da IA, configuração do editor, política de aprovação e recursos (FR-008).

### App (`apps`)
- `id`, `org_id`, `area_id`, `folder_id?`, `recipe_id`, `recipe_version_id`, `name` (único por organização; vira o
  subdomínio), `repo_ref` (organização/nome remoto e URL), `publisher_ref` (id do projeto/aplicação remota), `public_url`
  (`name` + sufixo), `terminal_enabled` (padrão falso), `last_publication_status`, `last_publication_at`,
  `created_by` (histórico apenas), `created_at`
- Estado exibido: `Criando`, `Pronto`, `Em pausa`, `Com problema` (derivado do provisionamento e do workspace).

### Workspace (`workspaces`)
- `id`, `org_id`, `app_id` (1:1), `container_id?` e `network_name?` (`averitor-net-{appId}`; existem só com o ambiente ligado), `data_path` (`/data/workspaces/{appId}`), `state` (`preparing` | `stopped` | `starting` |
  `running` | `stopping` | `error`), `image_version`, `ttl_started_at?` (início da contagem quando não há janela ativa),
  `last_activity_at`
- Regra: nasce `stopped` (Em pausa) ao fim do provisionamento (FR-001).

### Sessão de Janela (`window_sessions`)
- `id`, `workspace_id`, `user_id`, `kind` (`editor` | `terminal`), `opened_at`, `last_heartbeat_at`, `last_activity_at`,
  `closed_at?`, `closed_reason` (`user` | `disconnect` | `idle` | `takeover` | `stopped`)
- Regra: janela sem heartbeat por 45 s é fechada; inatividade além de `window.idle_minutes` fecha a janela.

### Bloqueio do Editor (`workspace_locks`)
- `workspace_id` (PK), `user_id`, `acquired_at`, `released_at?`, `grace_until?`
- Regras: só uma pessoa por vez; durante a carência só a mesma pessoa reabre; admin pode assumir ou liberar
  manualmente (FR-026a a c).

### Processo de Provisionamento (`provisioning_runs`, `provisioning_steps`)
- `runs`: `id`, `org_id`, `app_id`, `kind` (`create` | `update_recipe` | `delete`), `state`, `started_at`, `finished_at?`
- `steps`: `id`, `run_id`, `seq`, `name` (`validar`, `repositorio`, `acesso`, `chave_implantacao`, `ambiente`,
  `publicacao`, `webhooks`, `primeira_publicacao`), `state` (`pending` | `running` | `done` | `failed`), `output` (JSON
  sem segredos), `error_code`, `error_message` (em linguagem simples via chave i18n), `attempts`, `updated_at`
- Regras: idempotente; a nova tentativa recomeça da etapa `failed`.

### Alerta (`alerts`)
- `id`, `org_id`, `kind` (`ai_key_invalid`, `publication_failed`, `secret_exposed`, `capacity_full`, `provider_error`, `disk_limit`),
  `app_id?`, `severity`, `message_key`, `params`, `created_at`, `read_at?`, `read_by?`
- Alerta de segurança: `kind=secret_exposed` com `app_id`, `severity`, `rule`, `commit`, `path` (sem o valor do segredo).

### Análise de Segredos (`scan_results`)
- `id`, `app_id`, `scanned_at`, `status` (`clean` | `findings`), `trigger` (`push` | `daily`), `finding_count`

### Métricas (`metrics_samples`)
- `ts` (minuto), `scope` (`server` | `workspace`), `workspace_id?`, `mem_bytes`, `cpu_millis`, `disk_bytes`
- Retenção: `metrics.retention_days` (padrão 7).

### Registro de Auditoria (`audit_log`)
- `id`, `org_id`, `ts`, `actor_user_id`, `action` (`app.create`, `app.delete`, `app.move`, `workspace.pause`,
  `workspace.resume`, `lock.takeover`, `recipe.create`, `recipe.update`, `access.change`, `user.role_change`, ...),
  `target_type`, `target_id`, `details` (JSON sem segredos)
- Retenção: `audit.retention_months` (padrão 12); apagamento automático diário.

### Sessão de Login (`sessions`)
- `id` (hash), `user_id`, `created_at`, `expires_at`, `user_agent`

## Relacionamentos (resumo)

```text
orgs 1─* areas 1─* folders
orgs 1─* users *─* areas (area_members)
orgs 1─* connections
orgs 1─* recipes 1─* recipe_versions;  recipes *─* areas (recipe_areas)
areas 1─* apps *─1 recipe_versions;  apps *─0..1 folders
apps 1─1 workspaces 1─* window_sessions;  workspaces 1─0..1 workspace_locks
apps 1─* provisioning_runs 1─* provisioning_steps
apps 1─* scan_results;  orgs 1─* alerts / audit_log
```

## Transições de estado do workspace

```text
preparing ──(provisionamento ok)──> stopped
stopped ──(abrir / retomar)──> starting ──> running
running ──(sem janela ativa e TTL vencido / pausa manual / exclusão)──> stopping ──> stopped
qualquer ──(falha)──> error ──(tentar de novo / admin)──> stopped ou starting
```

`running` é recusado com o alerta `capacity_full` quando o número de ambientes ligados atinge `limits.max_running` (FR-026f).

## Validações principais (da spec)

- `apps.name`: minúsculas, números, hífen e underscore; único por organização (FR-034); sugestão de nome válido quando inválido.
- `users.email`: domínio dentro de `auth.allowed_email_domains` (FR-014b).
- Áreas e Receitas: só escolha por lista na criação de app (FR-021).
- Nenhum segredo em `config`, `output`, `details` ou logs (Princípio V).
