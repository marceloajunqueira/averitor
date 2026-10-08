# Contrato: API REST (alterações da 002)

Estende `specs/001-workspace-governance-platform/contracts/rest-api.md`. Mesmas convenções: base `/api/v1`, JSON, cookie de
sessão do Craftero, erros `{ "error": { "code", "params" } }` traduzidos pelo cliente, segredos só como `"set": true|false`.

Perfis nas tabelas: **A** = admin; **G** = gestor da publicação (admin, ou membro da área do app **com a liberação**
`publicationMgmtEnabled`); **M** = qualquer membro da área do app (estado simples). O guard de G responde `forbidden` a quem
não tem a liberação, também em chamadas diretas (FR-034).

## Gestão da publicação por app

| Método e caminho | Perfil | Descrição |
|---|---|---|
| `GET /apps/{id}/publication` | G | Resumo: `state` (`live`, `publishing`, `failed`, `none`), `address` (regra existente), `visibility`, `pinnedCommit`, `pendingChanges` (nº de variáveis pendentes), `drift`, `latest` (publicação mais recente), `gateway` (`receivingTraffic`, só visibilidade `protected` e `public`) |
| `GET /apps/{id}/publication/env` | G | Lista de variáveis: `name`, `isSecret`, `required`, `source`, `state`, `pending`, `value` (só se não secreta) e `set` |
| `POST /apps/{id}/publication/env` | G | Cria variável manual: `{ name, value, isSecret }` (`env.invalid_name`, `env.exists`) |
| `PUT /apps/{id}/publication/env/{name}` | G | Altera valor e/ou `isSecret`; corpo `{ value?, isSecret? }`; `value` ausente mantém o valor (permite trocar só `isSecret`) |
| `DELETE /apps/{id}/publication/env/{name}` | G | Exclui variável `manual` ou `unused`; `env.declared_in_use` se ainda é declarada |
| `POST /apps/{id}/publication/env/apply` | G | Aplica as pendências e reinicia; `202` com `publicationId`; `409 publication.in_progress` |
| `POST /apps/{id}/publication/deploy` | G | Nova publicação do último commit; `202`; `409 publication.in_progress`; `409 publication.pinned` se houver commit fixado (use `unpin`) |
| `POST /apps/{id}/publication/restart` | G | Reinicia o app; `202` |
| `POST /apps/{id}/publication/rollback` | G | `{ publicationId, confirm: true }`: fixa o commit daquela publicação (bem-sucedida) e publica; `409 publication.not_rollbackable` |
| `POST /apps/{id}/publication/unpin` | G | Volta a seguir o ramo publicado e publica |
| `GET /apps/{id}/publications?limit=` | G | Histórico: `id`, `source`, `commit`, `message`, `state`, `stage`, `failedStage`, `active`, `startedAt`, `finishedAt`, `pushedBy` |
| `GET /apps/{id}/publications/{pid}` | G | Detalhe com `stages: [{stage, at}]` |
| `GET /apps/{id}/publications/{pid}/log?offset=` | G | `{ text, nextOffset, done, truncated, source: "live" \| "stored" }`; valores de segredos substituídos por `***` |
| `GET /apps/{id}/publication/app-log?lines=` | G | Últimas linhas do app (máx. 500); `404 publication.capability_missing` se o destino não oferece |
| `GET /apps/{id}/publication/drift` | G | Compara variáveis e commit fixado com o destino; `{ drift: bool, items: [{name, kind}] }` e gera o alerta `drift` |

Respostas de leitura incluem `Cache-Control: no-store`. O estado simples (`state`) e a visibilidade também aparecem em
`GET /my/apps` para **M**, que não vê nenhuma rota acima.

## Acesso ao app (somente admin)

| Método e caminho | Perfil | Descrição |
|---|---|---|
| `PUT /apps/{id}/publication/access` | A | `{ visibility: "protected" \| "public", confirm?: true }`; `public` exige `confirm: true` (`access.public_requires_confirm`) e responde com o aviso a exibir; `unmanaged` não é aceito como destino |
| `GET /apps/{id}/publication/access` | A | `{ visibility, grants: [{email, grantedBy, createdAt}], members: n, loginConfigured: bool }` |
| `PUT /apps/{id}/publication/access/grants` | A | `{ email }`: concede (`access.email_invalid`, `access.domain_not_allowed`) |
| `DELETE /apps/{id}/publication/access/grants/{email}` | A | Retira (efeito dentro do prazo de revogação) |
| `PATCH /apps/{id}` | A | Campo novo `publicationMgmtEnabled` (boolean) ao lado de `terminalEnabled` |

## Configurações e conexões (admin)

| Método e caminho | Descrição |
|---|---|
| `GET/PUT /settings` | Campos novos: `appLoginConnectionId`, `appSessionHours`, `revocationMinutes`, `publicationLogRetentionDays`, `publicationLogMaxKB`, `publicationsPerApp` (validação com `settings.FieldError`; `appLoginConnectionId` deve ser uma conexão `identity` de provedor `oidc`: `settings.app_login_invalid`) |
| `POST /connections/{id}/test` | Sem mudança; para o provedor de login dos apps, testa a descoberta OIDC |
| `GET/PATCH /connections` | `config.gatewayUpstream` no destino de publicação |

## Fluxo de login dos apps (sem sessão do Craftero)

| Caminho | Descrição |
|---|---|
| `GET /apps-auth/start?host=&rd=&st=` | Chamado pelo gateway via redirecionamento do navegador. Valida `st` (assinado, host e `rd` relativos); guarda `nonce` em cookie de console de 10 min (`SameSite=Lax`); redireciona ao provedor de login dos apps |
| `GET /apps-auth/callback` | Retorno do provedor: confere `state`, `nonce`, `email_verified` e domínio autorizado; avalia a autorização do host (D4); redireciona ao host com `ticket` ou a `/apps-auth/denied?app=` |
| `GET /apps-auth/denied` | Rota da SPA: tela simples de acesso negado (com o nome do app e instruções: "peça acesso ao responsável") |

O endereço de retorno `{PublicURL}/apps-auth/callback` precisa ser cadastrado pelo admin no provedor (Google ou Microsoft); a tela
de configuração o exibe com botão de copiar.

## Rotas internas do gateway (bearer `CRAFTERO_GATEWAY_TOKEN`; não expor no ingresso)

| Método e caminho | Descrição |
|---|---|
| `GET /internal/gateway/snapshot` | Snapshot de acesso (ver `gateway.md`); suporta `If-None-Match` e `?wait=30` (espera por mudança); `304` quando igual |
| `POST /internal/gateway/heartbeat` | `{ version, hosts: [{host, lastSeen}] }`: alimenta `gateway.receivingTraffic` e o alerta `app_login_unavailable` |

## Códigos de erro novos

`publication.in_progress`, `publication.pinned`, `publication.not_rollbackable`, `publication.capability_missing`,
`env.invalid_name`, `env.exists`, `env.declared_in_use`, `access.public_requires_confirm`, `access.email_invalid`,
`access.domain_not_allowed`, `settings.app_login_invalid`, `app.login_not_configured`. Todos têm texto em `pt-BR.json`
(nenhum texto fixo no servidor).

## Auditoria (leitura, sem mudança de rota)

`GET /audit?action=repo.push&from=&to=&actor=` e demais filtros existentes cobrem os eventos novos (`data-model.md`). A tela
de auditoria passa a exibir `message`, `branch` e o selo "fora do Craftero" para `repo.push`.
