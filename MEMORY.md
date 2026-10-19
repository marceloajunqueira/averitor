# MEMORY.md — Averitor

Memória persistente do projeto. Leia primeiro ao abrir uma sessão; atualize a cada mudança relevante.

## O que o app faz

O Averitor é uma plataforma de governança de workspaces: o admin cria **Receitas**; a partir delas, cada **área** da
empresa ganha apps com repositório (Gitea/GitHub), ambiente de edição com IA no navegador (contêiner Docker por app) e
publicação (Coolify). Detalhes em [docs/requisitos.md](docs/requisitos.md) e nas specs em `specs/001..003`.

- Backend Go (`cmd/averitor`, `internal/*`), frontend em `web/` (embutido no binário), imagem do ambiente em
  `workspace-image/`, instalação em `deploy/`.
- Agentes de conversa nos ambientes: Zoo Code, GitHub Copilot e OpenCode (este atrás de `ENABLE_AGENTS=opencode`).
  O suporte ao OpenHands foi removido.
- Meta de peso: Averitor em menos de 512 MB (constituição, princípio I; `tests/memory`).

## Observação sobre este ambiente

Esta pasta (`~/averitor`) é o **código da própria plataforma**, não o modelo inicial React/Express descrito no
AGENTS.md. Não há `package.json` na raiz nem prévia na porta 3000. Máquina do ambiente: `aarch64`, ~24 GB de RAM;
o `go` não vem instalado e compilar `modernc.org/sqlite` aqui é muito lento e chega a ser morto por falta de memória.
Para validar, use uma máquina com mais memória (`make test`, `make lint`).

## Decisões e histórico relevante

- 2026-10-19 — **Bug: ambiente não abria mais depois de o contêiner morrer.** Causa: `opencode web` recebeu SIGKILL
  (provável OOM, limite de 1024 MB da Receita), o entrypoint saiu com 137, mas o banco seguiu com o ambiente como
  `running`. Todo `Open` caía em `writeIdentity` ("o ambiente encerrou logo ao iniciar") e nunca religava; só o
  `Reconcile` (ao reiniciar o Averitor) corrigia. **Correção** em `internal/workspaces/service.go`: `Open` confere
  `containerAlive`; se o contêiner não roda, chama `markStopped` (fecha janelas, libera bloqueio, zera TTL) e segue
  o fluxo normal de ligar. `Reconcile` passou a usar o mesmo `markStopped`.
  - **Não validado**: `go build/test` não rodaram aqui (memória). Falta rodar `go test ./internal/workspaces/` e
    escrever um teste para o caminho "banco diz running, contêiner morto".
  - Causa da morte dos contêineres: ver o item "Causa raiz confirmada" abaixo.
- 2026-10-19 — **Causa raiz confirmada: falta de memória.** O contêiner do editor tem limite de 1 GiB
  (`memory.limit_in_bytes`), `max_usage` igual ao limite e `oom_kill` = 18. O extension host (~480 MB) é o maior
  processo e leva SIGKILL repetido ("Remote Extension host terminated unexpectedly 3 times"). O mesmo vale para os
  ambientes do OpenCode. Mudanças: `DefaultResources.MemoryMB` 1024 → **2048** (`internal/recipes/service.go`);
  vale só para Receitas sem memória definida, as que gravaram 1024 explicitamente precisam ser editadas.
- 2026-10-19 — **Commit do botão Publicar** (`internal/workspaces/actions.go`, `commitMessage`): antes a mensagem era
  sempre "Alterações feitas no Averitor". Agora o assunto traz as contagens (novos/alterados/removidos) e o corpo
  lista `A/M/D caminho` (até 100 arquivos), para o que a IA não commitou. Chaves i18n `commit.summary` e `commit.more`. É um commit por clique, não
  um por alteração. Testes em `internal/workspaces/commitmsg_test.go`.
- 2026-10-19 — **IA commita, só o botão envia** (decisão da pessoa): `internal/prompts/blocks/core.md` agora manda a
  IA fazer `git commit` local por mudança coerente (mensagem específica, sem `.env`/segredos, sem reescrever
  histórico) e continua proibindo `git push`; `internal/workspaces/agentcfg.go` nega `git push` e `git push *` em
  qualquer política (e `git push` no `deniedCommands` do Zoo) (o `git commit` já era permitido na política "safe"). `save` envia todos os commits à frente de
  `origin` e devolve `commits`/`summary` (auditoria `workspace.save`). O commit gerado no botão cobre só o que
  sobrou. Não valida o que a IA escreve: a qualidade das mensagens depende do prompt. O Copilot/Zoo usam o mesmo
  prompt; o bloqueio de push por regra cobre o OpenCode (`commandRules`) e o Zoo (`deniedCommands`, `safeDenied`); o Copilot só segue o prompt.
- 2026-10-19 — **Painel Operação** (`web/src/pages/OperationsPage.ts`): cada app mostra memória, CPU e disco, cada um
  com barra proporcional ao limite da Receita. API: novo campo `memLimitBytes` em `/api/v1/operations`.
- O aviso `could not read Username for 'https://gitea...'` no log do ambiente é esperado no primeiro boot (o token
  `~/.averitor/git-token` só é gravado depois que o contêiner sobe); não é a causa do bug acima.

## Integrações (ver [docs/integracoes.md](docs/integracoes.md))

Gitea ou GitHub (origem), Coolify (publicação), OIDC (login), modelo de IA compatível com OpenAI, Docker via
`docker-socket-proxy`, gateway opcional para apps publicados.

## Variáveis de ambiente (só nomes)

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC).
Opcionais: `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `PROVISION_CONCURRENCY`, `START_CONCURRENCY`,
`STOP_CONCURRENCY`, `DATA_DIR`, `DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE`, `WORKSPACE_IMAGE_OPENCODE`,
`ENABLE_AGENTS`, `WORKSPACE_UID`. Gateway: `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`,
`CERT_RESOLVER`, `INSTANCE`, `GATEWAY_CONTROL_URL`, `GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`,
`GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR`. Descrição completa em [deploy/README.md](deploy/README.md).

## O que falta fazer

- Rodar `go vet ./...` e `go test ./internal/workspaces/ ./internal/api/ ./internal/recipes/` numa máquina com mais
  memória: nenhuma das mudanças de Go de 2026-10-19 foi compilada aqui (só `gofmt`, e a lógica do commit foi testada
  isolada). O frontend passou em `tsc`, `eslint` e `vitest`.
- Escrever teste para o caminho do `Open` com contêiner morto (precisa de um `Runtime` falso).
- Rodar o e2e (`tests/e2e`) da tela Operação.
- Subir a memória das Receitas existentes que gravaram 1024 MB.
- Decidir com a pessoa se `docs/` ganha mais conteúdo (os arquivos `agents-exemplo.md`, `providers.md`,
  `recipe-prompts.md` e `release-checklist.md` já existiam e foram mantidos).

## Documentação

`README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md` (criados em 2026-10-19), além dos
arquivos anteriores de `docs/` e das specs em `specs/`.
