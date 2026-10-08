# Modelo de Dados: Gestão da publicação

Estende o modelo da 001 (`specs/001-workspace-governance-platform/data-model.md`) com a migração
`internal/db/migrations/0011_publication_mgmt.sql`. Todas as tabelas novas têm `org_id` (Princípio VII). Datas em RFC 3339 UTC, como
nas demais tabelas.

## Alterações em tabelas existentes

### `apps`

| Coluna | Tipo | Regra |
|---|---|---|
| `publication_mgmt_enabled` | INTEGER NOT NULL DEFAULT 0 | Liberação da gestão aos membros da área (FR-033); só o admin altera |
| `visibility` | TEXT NOT NULL CHECK IN (`protected`,`public`,`unmanaged`) | Apps novos nascem `protected`; apps anteriores à migração viram `unmanaged` (FR-029, casos de borda) |
| `pinned_commit` | TEXT NOT NULL DEFAULT '' | SHA fixado por "voltar versão"; vazio = segue o ramo publicado |
| `last_publication_status` | (já existe) | Continua refletindo a última publicação (`running`, `success`, `failed`) |

A migração faz `UPDATE apps SET visibility = 'unmanaged'` para os existentes; o padrão da coluna para novos é `protected`
(definido pela criação do app no código, não pelo DEFAULT, para não marcar apps existentes como protegidos).

### `org_settings` (JSON `general`) — novos campos de `settings.Settings`

| Campo | Padrão | Regra |
|---|---|---|
| `appLoginConnectionId` | `""` | Conexão `identity` de provedor `oidc` usada no login dos apps; vazio = não configurado |
| `appSessionHours` | 8 | 1 a 72 |
| `revocationMinutes` | 5 | 1 a 15; teto da revalidação do gateway (FR-028) |
| `publicationLogRetentionDays` | 30 | 7 a 180 |
| `publicationLogMaxKB` | 256 | 64 a 1024; trecho final do log guardado por publicação |
| `publicationsPerApp` | 50 | 10 a 200 |

### `connections` (config do destino de publicação)

`config.gatewayUpstream`: endereço interno do Traefik do Coolify alcançado pelo gateway (por exemplo `http://coolify-proxy:80`);
usado apenas pelo gateway e devolvido no snapshot por host.

## Tabelas novas

### `app_env_vars`

| Coluna | Tipo | Regra |
|---|---|---|
| `id` | TEXT PK | |
| `org_id` | TEXT NOT NULL → `orgs` | |
| `app_id` | TEXT NOT NULL → `apps` ON DELETE CASCADE | |
| `name` | TEXT NOT NULL | `^[A-Za-z_][A-Za-z0-9_]{0,127}$` (FR-009); único por app |
| `is_secret` | INTEGER NOT NULL | Inferido por nome na detecção; alterável |
| `required` | INTEGER NOT NULL DEFAULT 0 | `${NOME:?…}` no `compose.yaml` |
| `source` | TEXT CHECK IN (`declared`,`manual`) | `manual` = criada pelo portal |
| `state` | TEXT CHECK IN (`declared`,`set`,`unused`) | `declared` = sem valor; `unused` = deixou de ser declarada |
| `value_sealed` | BLOB NULL | Valor selado (`secrets.Sealer`); nunca devolvido se `is_secret` |
| `value_hash` | TEXT NOT NULL DEFAULT '' | Hash do valor atual (detecta pendência e deriva) |
| `applied_hash` | TEXT NOT NULL DEFAULT '' | Hash do valor aplicado no destino |
| `updated_by` | TEXT → `users` | |
| `updated_at` | TEXT NOT NULL | |

- **Valor**: até 8 KB; sem quebra de linha para variáveis de uma linha (o destino as trata como texto).
- **Pendente**: `value_hash != applied_hash` ou variável nova com valor, ou excluída que ainda existe no destino.
- **Transições de `state`**: `declared` → `set` (valor informado) → `declared` (valor removido); `declared|set` → `unused`
  (não aparece mais no `compose.yaml` e `source=declared`); `unused` → `declared|set` (volta a aparecer);
  excluir uma `unused` ou `manual` apaga a linha e marca a exclusão pendente no destino.
- **Exclusão**: variável `declared` ainda referenciada não pode ser excluída (`env.declared_in_use`).

### Política de acesso (migração 0013)

`apps.access_mode` (`areas` | `emails`, padrão `areas`; `visibility = 'public'` é o terceiro modo, só o admin define), `app_access_areas`
(áreas liberadas do app; vazio = a área do app) e `app_access_sync` (estado da sincronização com o provedor de acesso: ids remotos,
hash do que foi enviado, `synced|error`, erro sem segredos). `connections.kind` ganha `access` (provedor `cloudflare`). A política é
editável por quem gere a publicação; áreas fora das suas, e o modo público, só o admin.

### `app_access_grants`

No modo de e-mails específicos, esta tabela guarda a lista do app.

| Coluna | Tipo | Regra |
|---|---|---|
| `org_id` | TEXT NOT NULL | |
| `app_id` | TEXT NOT NULL → `apps` ON DELETE CASCADE | |
| `email` | TEXT NOT NULL | Minúsculas; formato validado; domínio deve estar entre os autorizados da conexão de login dos apps (FR-027) |
| `granted_by` | TEXT → `users` | |
| `created_at` | TEXT NOT NULL | |
| PK (`app_id`, `email`) | | |

### `publications`

| Coluna | Tipo | Regra |
|---|---|---|
| `id` | TEXT PK | |
| `org_id`, `app_id` | TEXT NOT NULL | `app_id` → `apps` ON DELETE CASCADE |
| `source` | TEXT CHECK IN (`push`,`manual`,`env_apply`,`rollback`,`unpin`,`retry`) | Origem da tentativa |
| `push_id` | TEXT → `repo_pushes` | Só em `push` |
| `commit_sha` | TEXT NOT NULL DEFAULT '' | SHA completo quando conhecido |
| `commit_message` | TEXT NOT NULL DEFAULT '' | Primeira linha, até 200 caracteres |
| `state` | TEXT CHECK IN (`queued`,`running`,`success`,`failed`,`cancelled`) | |
| `stage` | TEXT CHECK IN (`queued`,`fetching`,`building`,`starting`,`verifying`,`live`,`failed`) | Etapa atual ou a que falhou (`failed_stage`) |
| `failed_stage` | TEXT NOT NULL DEFAULT '' | Preenchido ao falhar |
| `remote_ref` | TEXT NOT NULL DEFAULT '' | Identificador da publicação no destino (UUID do deployment) |
| `active` | INTEGER NOT NULL DEFAULT 0 | 1 na publicação em uso (no máximo uma por app) |
| `started_at` | TEXT NOT NULL | |
| `finished_at` | TEXT | |
| `stage_log` | TEXT NOT NULL DEFAULT '[]' | Lista JSON `[{stage, at}]` (horário de cada etapa, FR-010) |
| `log_tail` | TEXT NOT NULL DEFAULT '' | Último trecho do log (≤ `publicationLogMaxKB`), sem segredos |
| `log_truncated` | INTEGER NOT NULL DEFAULT 0 | 1 se o início foi cortado |
| `created_by` | TEXT → `users` | Nulo em publicação disparada por push |

- **Índices**: (`app_id`, `started_at` DESC); índice parcial único em `app_id` onde `state IN ('queued','running')` (impede
  publicações simultâneas, FR-036); índice parcial único em `app_id` onde `active = 1`.
- **Transições**: `queued → running → success | failed`; `queued|running → cancelled` (substituída por uma mais recente);
  ao virar `success`, vira `active` e a anterior perde `active`. Falha nunca altera `active`.
- **Retenção**: apaga publicações acima de `publicationsPerApp` ou mais antigas que `publicationLogRetentionDays`, preservando
  a ativa e a última que falhou.

### `repo_pushes`

| Coluna | Tipo | Regra |
|---|---|---|
| `id` | TEXT PK | |
| `org_id`, `app_id` | TEXT NOT NULL | |
| `delivery_id` | TEXT NOT NULL | Cabeçalho de entrega do provedor; único por (`app_id`, `delivery_id`), descarta duplicados |
| `received_at` | TEXT NOT NULL | |
| `ref` | TEXT NOT NULL | Por exemplo `refs/heads/main` |
| `branch` | TEXT NOT NULL | |
| `published_branch` | INTEGER NOT NULL | 1 se `branch` é o ramo publicado |
| `pusher_login` | TEXT NOT NULL | Conta que fez o envio, conforme o provedor |
| `pusher_user_id` | TEXT → `users` | Usuário do Craftero com o mesmo e-mail (nulo = "fora do Craftero") |
| `origin` | TEXT CHECK IN (`editor`,`external`) | D11 |
| `author_name`, `author_email` | TEXT | Autor do último commit (informativo) |
| `commit_count` | INTEGER NOT NULL | |
| `head_sha` | TEXT NOT NULL | |
| `head_message` | TEXT NOT NULL | Primeira linha, até 200 caracteres; sem conteúdo do código |
| `publication_id` | TEXT → `publications` | Publicação disparada, se houve |

Retenção igual à da auditoria (`auditRetentionMonths`). Os dados completos ficam aqui; a auditoria guarda a referência e os
campos resumidos.

## Ações novas na auditoria (`audit_log.action`)

| Ação | Alvo | Detalhes (sem segredos) |
|---|---|---|
| `repo.push` | app | `branch`, `pusher`, `pusherUser` (nome ou "fora do Craftero"), `origin`, `commits`, `sha`, `message`, `authorEmail`, `published` |
| `publication.start` | app | `source`, `publicationId`, `commit` |
| `publication.finished` | app | `publicationId`, `result`, `failedStage`, `durationMs` |
| `publication.restart` | app | `source` |
| `publication.rollback` | app | `toPublicationId`, `commit` |
| `publication.unpin` | app | `commit` |
| `env.set` / `env.delete` | app | `name`, `isSecret` (nunca o valor) |
| `env.apply` | app | `names` (lista), `publicationId` |
| `app.visibility` | app | `from`, `to` |
| `app.access.policy` | app | `mode`, `areaIds` |
| `app.access.grant` / `app.access.revoke` | app | `email` (lista do modo de e-mails específicos) |
| `app.publication_mgmt` | app | `enabled` |
| `settings.app_login` | org | `connectionId` |

Todas gravam o autor (`actor_user_id`); pushes e publicações disparados por push têm autor nulo (sistema) e o nome vem
em `details.pusherUser`. O filtro de ação existente (`GET /audit?action=`) funciona sem mudança.

## Alertas novos (`alerts.Kind`)

| Tipo | Gravidade | Disparo |
|---|---|---|
| `env_missing` | média | Variável nova declarada (ou obrigatória) sem valor |
| `drift` | baixa | Diferença entre Craftero e destino detectada ao abrir a seção |
| `app_login_unavailable` | alta | App `protected` sem provedor de login dos apps configurado ou com erro de descoberta |
| `publication_failed` | alta | (existente) agora com `stage` em `Params` |

## Entidades de memória do gateway (não persistidas no banco)

| Entidade | Conteúdo |
|---|---|
| `Snapshot` | `version`, `generatedAt`, `routes[host] = {appId, visibility, upstream, emails[]}`, `sessionHours`, `revocationMinutes` |
| `Ticket` | `host`, `email`, `name`, `exp`, `nonce` (JWS HS256 por `go-jose`); uso único por `nonce` em memória por 2 min |
| `Cookie` | `host`, `email`, `name`, `iat`, `exp` (HMAC, por host) |

O snapshot só contém e-mails de quem pode abrir o app (membros, admins e concedidos); a API interna exige o bearer do gateway.
