# Contrato: API REST do Craftero

Base: `/api/v1`. JSON. Autenticação por cookie de sessão (OIDC). Erros seguem o formato
`{ "error": { "code": "app.name_taken", "params": { ... } } }`; o cliente traduz `code` pelo catálogo i18n (nunca há texto
fixo no servidor). Perfis: `admin` (tudo) e `user` (somente `GET /me`, `GET /my/apps` e abrir ambiente). Respostas
nunca contêm segredos (chaves, tokens); campos secretos aparecem como `"set": true|false`.

## Sessão e perfil

| Método e caminho | Perfil | Descrição |
|---|---|---|
| `GET /auth/login` | público | Inicia o login OIDC |
| `GET /auth/callback` | público | Conclui o login, cria o usuário se novo (`role=user`, sem áreas), recusa domínio não autorizado (`auth.domain_not_allowed`) |
| `POST /auth/logout` | logado | Encerra a sessão |
| `GET /me` | logado | Perfil, idioma e marca visível (nome e logotipo da empresa); `areas: []` gera a tela "Nenhuma área de trabalho" |

## Telas do user

| Método e caminho | Descrição |
|---|---|
| `GET /my/apps` | Lista dos ambientes do usuário (nome, estado, endereço publicado, resultado da última publicação, quem está usando) |
| `POST /my/apps/{id}/open` | Abre o ambiente: retoma se estiver em pausa, adquire o bloqueio ou responde `workspace.in_use` (com `user` e `since`) ou `capacity.full` |
| `POST /my/apps/{id}/terminal` | Abre o terminal (só se `terminal_enabled` ou admin); não usa o bloqueio |

## Áreas, usuários e acesso (admin)

| Método e caminho | Descrição |
|---|---|
| `GET/POST /areas`, `PATCH/DELETE /areas/{id}` | CRUD; `DELETE` responde `area.has_apps` (com a lista) se houver apps |
| `PUT/DELETE /areas/{id}/members/{userId}` | Adiciona/remove membro e sincroniza com o provedor (revogação em até 5 min) |
| `GET /users`, `POST /users`, `PATCH /users/{id}` | Lista as pessoas; `POST` cadastra uma pessoa pelo e-mail antes do primeiro acesso (`email`, `name` opcional; perfil `user`; repetido: `user.email_taken`, inválido: `user.bad_email`) para poder pô-la em áreas, e o login a reconhece pelo e-mail (o filtro de domínios do login continua valendo); alterar `role` (o último admin não pode ser rebaixado: `user.last_admin`) |
| `GET/POST/PATCH/DELETE /folders` | Pastas dentro de áreas |

## Receitas (admin)

| Método e caminho | Descrição |
|---|---|
| `GET /recipes`, `POST /recipes` | Lista/cria Receita e a versão 1 |
| `POST /recipes/{id}/versions` | Nova versão (não altera apps existentes) |
| `PUT /recipes/{id}/areas` | Áreas às quais a Receita está disponível |
| `DELETE /recipes/{id}` | Bloqueado com `recipe.in_use` (lista de apps) |

## Apps e workspaces (admin)

| Método e caminho | Descrição |
|---|---|
| `GET /apps`, `GET /apps/{id}` | Apps, estado, etapas de provisionamento e último resultado de publicação |
| `POST /apps` | Cria app: `{ name, areaId, recipeId, folderId? }`; valida nome único (`app.name_taken`) antes de iniciar; responde `202` com `runId` |
| `POST /apps/{id}/retry` | Retoma o provisionamento da etapa que falhou |
| `POST /apps/{id}/move` | Move para outra área/pasta |
| `POST /apps/{id}/recipe` | Troca/atualiza a Receita (instruções da IA, editor, aprovação e recursos) |
| `PATCH /apps/{id}` | Ex.: `terminalEnabled` |
| `DELETE /apps/{id}` | Só admin; corpo `{ keepRepo, keepPublication, confirm: true }` |
| `POST /apps/{id}/workspace/stop` / `start` | Pausa/retoma manual |
| `POST /apps/{id}/workspace/lock/release` | Libera o bloqueio |
| `POST /apps/{id}/workspace/takeover` | Assume o editor (desconecta o usuário atual com o aviso) |
| `GET /runs/{runId}` | Etapas e estados (`pending`, `running`, `done`, `failed`) com mensagem traduzível |

## Conexões, marca e configurações (admin)

| Método e caminho | Descrição |
|---|---|
| `GET/POST/PATCH/DELETE /connections`, `POST /connections/{id}/test` | Integrações: origens, destinos e provedores de login (`kind` `repo`, `publisher`, `identity`); credenciais só de escrita. `config.domainSuffix` (destino de publicação), `config.allowedEmailDomains`, `config.issuer`, `config.clientId` e `config.preset` (login OIDC), `config.authMode: "app"`, `appId` e `installationId` (GitHub App; a credencial é a chave privada). O último provedor de login não pode ser excluído (`connection.last_login`) |
| `GET/POST/PATCH/DELETE /ai-keys` | Chaves de IA: nome, endereço, modelo, janela de contexto, imagens e segredo (só de escrita); `apps` diz quantos apps usam a chave; excluir uma chave em uso devolve `ai_key.in_use` |
| `GET/PUT /settings` | TTL, inatividade da janela, carência, máximo de ambientes ligados, retenções |
| `GET/PUT /branding`, `PUT /branding/logo` | Logotipo e cor principal da empresa |
| `GET /github-app/register?org=&baseUrl=`, `GET /github-app/callback` | Registro do GitHub App por manifesto (admin): a primeira devolve a página que envia o manifesto ao GitHub; a segunda recebe `code` e `state`, cria a integração do GitHub e o login com GitHub (desligado, `config.enabled: false`) e leva à instalação do App |
| `GET /auth/providers` (sem sessão) | Provedores de login para a tela de entrada (`id`, `name`, `preset`); `GET /auth/login?provider={id}` inicia o login |

## Operação, alertas e auditoria (admin)

| Método e caminho | Descrição |
|---|---|
| `GET /operations` | Estado de cada ambiente, quem usa, ligados/máximo, início do TTL, consumo de memória/CPU/disco |
| `GET /operations/history?scope=&workspaceId=&from=&to=` | Histórico dos últimos 7 dias |
| `GET /alerts`, `POST /alerts/{id}/read` | Painel de alertas com contador de não lidos |
| `GET /audit?from=&to=&action=&actor=` | Trilha de auditoria |
| `GET /security` | Resumo por app: `Sem alertas` ou achados, com data da última análise |

## Webhooks recebidos (sem sessão, assinatura)

| Caminho | Origem | Ação |
|---|---|---|
| `POST /hooks/repo/{provider}/{appId}` | Gitea/GitHub (`push`) | Enfileira varredura de segredos e consulta o resultado da publicação |

## Proxy e terminal (fora do prefixo `/api/v1`)

| Caminho | Descrição |
|---|---|
| `/w/{slug}/…` | Proxy do editor (HTTP e WebSocket), com verificação de sessão, bloqueio e heartbeat |
| `/t/{slug}` (WebSocket) | Terminal por `docker exec`, com heartbeat; conta como janela para o TTL |
| `POST /w/{slug}/_heartbeat` | Heartbeat da janela a cada 15 s (feito pela SPA no contêiner de moldura) |

## Códigos de erro principais

`auth.domain_not_allowed`, `app.name_taken`, `app.name_invalid`, `area.has_apps`, `recipe.in_use`, `user.last_admin`, `user.email_taken`, `user.bad_email`,
`workspace.in_use`, `capacity.full`, `provider.unreachable`, `provider.credentials_invalid`,
`provisioning.step_failed`, `forbidden`, `not_found`.
