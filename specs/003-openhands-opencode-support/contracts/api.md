# Contrato: API e rotas do proxy (novas e alteradas)

Segue as convenções existentes: JSON, erros `{ "error": { "code", "params" } }` com códigos estáveis (o texto é da SPA, por
i18n), autenticação pela sessão, `Guards` do `router.go` (`Auth`, `Admin`), registro de auditoria por ação. Rotas de pessoa
ficam em `/api/v1/my/apps/{id}/…`; o `Craftero` usa o `{id}` do app, como o `open` atual.

## Rotas do proxy do ambiente (`/w/{slug}/…`)

Todas exigem sessão, pertencimento à área e, exceto `_ready`, o bloqueio de edição da pessoa (mesmas checagens e códigos de
`workspace.not_running`, `workspace.not_open` e `workspace.in_use` do editor).

| Rota | Método | Resposta | Observação |
|---|---|---|---|
| `/w/{slug}/_ready` | GET | `200 {"ready":true}` ou `503 {"ready":false}` | **Nova.** Sonda o `readyPath` do agente; não conta como atividade |
| `/w/{slug}/_heartbeat`, `_close` | POST | como hoje | Sem mudança |
| `/w/{slug}/preview/…` | qualquer (e WebSocket) | resposta do app | **Nova.** Encaminha para `{contêiner}:{preview_port}` sem o prefixo `/w/{slug}/preview`; ver abaixo |
| `/w/{slug}/…` (demais) | qualquer | resposta do agente | Sem mudança de comportamento; destino continua `:13337` |

**Cabeçalhos da rota `preview/`** (isolamento, `research.md` R7):

- Resposta: `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads` (sem
  `allow-same-origin`), `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy: same-origin`,
  `Access-Control-Allow-Origin: *` (sem credenciais) e remoção de `Set-Cookie` de domínio ou caminho acima do prefixo.
- Requisição ao app: sem o cookie de sessão do Craftero; `Origin: null` reescrito para o `Host` público.
- Atividade: cada requisição chama `noteActivity` (R14). Erros do app (`502`/`503`) devolvem uma página simples que leva à
  `PreviewPage`, sem detalhes técnicos.

## Rotas de API novas

| Método e caminho | Guard | Corpo / Resposta | Erros |
|---|---|---|---|
| `GET /api/v1/my/apps/{id}/changes` | `Auth` + bloqueio de edição | `{ "files":[{"path","status"}], "count", "ahead", "notice" }`, comparado com `origin/main` (`status`: `added`, `modified`, `deleted`; `ahead`: commits ainda não enviados; `notice`: código do aviso do agente, por exemplo `state_reset`, ou vazio) | `workspace.not_running`, `workspace.in_use` |
| `POST /api/v1/my/apps/{id}/save` | `Auth` + bloqueio de edição | `200 {"result":"pushed","commit"}` ou `{"result":"nothing"}`; commit local e `push` só em avanço rápido, **sem mesclagem automática** | `409 repo.conflict` (o repositório avançou; trabalho preservado no commit local), `502 repo.unreachable`, `workspace.not_running` |
| `POST /api/v1/my/apps/{id}/preview` | `Auth` + bloqueio de edição | `{ "state":"starting"\|"running"\|"unconfigured"\|"failed", "url" }` | `workspace.not_running` |
| `GET /api/v1/my/apps/{id}/preview` | `Auth` + bloqueio de edição | mesma forma, só sondagem (não inicia) | — |
| `GET /api/v1/my/apps/{id}/publication` | `Auth` + bloqueio de edição | `{ "state":"queued"\|"building"\|"live"\|"failed", "at" }` | `404` se não há publicação |
| `POST /api/v1/apps/{id}/recipe/check` | `Admin` | corpo `{ "recipeId" }` → `{ "warnings":[{"code","params"}] }` | `recipe.unavailable`, `recipe.incompatible` |

Códigos de aviso de `recipe/check`: `agent.key_unsupported` (tipo de chave que o agente não aceita), `agent.key_missing`
(os agentes de conversa exigem chave) e `agent.context_small` (`ContextWindow` abaixo do mínimo). A aplicação real continua em
`POST /api/v1/apps/{id}/recipe` e **não** é bloqueada pelos avisos (o admin decide); o bloqueio é na abertura.

## Rotas existentes alteradas

| Rota | Mudança |
|---|---|
| `POST /api/v1/my/apps/{id}/open` | `OpenResult` ganha `agent`, `ui`, `preview`; pode devolver `409 agent.incompatible` com `params.reason` (`key_missing`, `key_unsupported`, `context_small`) em vez de ligar o ambiente |
| `GET /api/v1/me` | Ganha `language` |
| `GET/PUT /api/v1/settings` (`Admin`) | Ganha `language` (`pt-BR` ou `en-US`); valor inválido → `settings.invalid`; troca audita `settings.language` |
| `GET/POST /api/v1/recipes`, `/recipes/{id}/versions` (`Admin`) | `editorConfig.agent` aceita `opencode` e `openhands`; versão ganha `previewPort`; valida a regra de `startCommand` e `previewPort` |
| `POST /api/v1/apps/{id}/recipe` (`Admin`) | A auditoria `app.recipe` passa a incluir `fromAgent` e `toAgent` |

## Rotas da SPA (não são API)

| Rota | Conteúdo |
|---|---|
| `/open/{id}` (existente) | Moldura: sonda `_ready`; para `ui=chat`, a barra mostra **Ver o app**, **Salvar no repositório** e o estado da publicação |
| `/preview/{id}` (nova) | `PreviewPage`: chama `POST …/preview`, mostra o andamento em linguagem simples e, com o app no ar, troca para `/w/{slug}/preview/`; mensagens de `unconfigured` e `failed` por i18n |

## Códigos de erro novos (i18n em `pt-BR.json` e `en-US.json`)

`agent.incompatible`, `agent.key_missing`, `agent.key_unsupported`, `agent.context_small`, `repo.conflict`,
`repo.unreachable`, `repo.nothing_to_save`, `preview.unconfigured`, `preview.failed`, `settings.invalid` (se ainda não existe).

## Testes de contrato (`tests/contract`, `httptest`)

- `_ready`: `200` quando o upstream de teste responde; `503` quando não; exige sessão, área e bloqueio.
- `preview/`: cabeçalhos de isolamento presentes; cookie removido; `Origin: null` reescrito; sem sessão, área ou bloqueio → negado;
  conta como atividade.
- `save`: caminhos `pushed`, `nothing`, `conflict` (repositório avançou, sem mesclagem automática e com o trabalho preservado no commit local) e `unreachable`, com repositório de teste.
- Preview isolada: um teste de navegador executa `fetch('/api/v1/me', {credentials:'include'})` dentro da prévia e confirma a falha.
- `open`: bloqueia com `agent.incompatible` e cria o alerta; os agentes atuais não mudam.
- `settings`/`me`: idioma ida e volta, com auditoria.
- Nenhuma rota `GET` nova ou existente da API altera estado (R7).
