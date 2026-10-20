# MEMORY.md — Averitor

Memória persistente do projeto. Leia primeiro ao abrir uma sessão; atualize a cada mudança relevante.

> **Manutenção (obrigatória):** este arquivo é lido a cada sessão e consome tokens (limite de TPM da API). Mantenha-o
> abaixo de ~6 KB. Ao passar disso, ou a cada ~5 atualizações, resuma-o: condense entradas antigas do histórico em
> poucas linhas, apague o que já está no código, nos docs ou no Git, e preserve decisões de negócio, variáveis de
> ambiente, pendências e armadilhas. Detalhes longos vão para `docs/`, não para cá.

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

## Spec 004 — Multi-tenant e Central de Administração (em andamento)

Branch `004-multi-tenant-central`; spec/plano/tarefas em `specs/004-multi-tenant-central/` (tasks.md marca o progresso).
Go de teste: `export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`.
- **Regra de segurança**: tudo novo fica atrás do modo multi-tenant (ainda recusado no boot por `ErrMultiTenantNotReady`)
  ou em código não ligado; o standalone existente não pode mudar. "Publicar alterações" empurra para `main` (a instância de
  teste atualiza sozinha por webhook): rode a suíte e o teste de memória/atualização antes de cada commit.
- **Feito e já em `main` (Fases 1–3)**: um `tenant.db` por tenant (`<DATA>/tenants/<id>/`), `platform.db`, migração
  automática do `averitor.db` legado (backup `averitor.db.pre-004`), chaves por tenant (HKDF) com recifragem em segundo
  plano, sessões legadas preservadas, modo standalone (`AVERITOR_MODE`, `SUPER_ADMIN_EMAILS`), fila/agendador por tenant.
- **Feito, ainda não publicado (commits locais após `475a73d`)**: Fase 4 (super admins, login/rotas da central, despacho por host,
  gateway com `Portals`/`Suspended`, `SnapshotAll`), Fase 5 (ciclo de vida do tenant: criar retomável, convites, suspender/
  reativar, renomear com alias, remover com retenção; `Publisher.Stop/Start`; guarda do tenant suspenso; `internal/tenantlife`),
  telas web da central (`web/src/central/`, carregadas só no host da central), `tenant import-installation|export|import|resync-webhooks`, `convert-to-multi-tenant` (só `--dry-run`: travado por `platform.MultiTenantSupported=false`) e rotas globais de operação (`internal/api/platform_ops_handlers.go`, ainda sem ligar ao `main.go`)
  (`internal/tenantexport`, `cmd/averitor/tenant_cmd.go`). Efeitos no standalone: host desconhecido no gateway devolve página
  neutra 404; um chunk JS novo só é baixado na central. Nada disso liga sozinho.
- **Proxy de IA (feito, atrás de `AI_PROXY=1`, desligado por padrão)**: `internal/aiproxy` (servidor, medidor JSON/SSE, credenciais
  `avt_…`, eventos em lote, relatório), migração tenant `0025_ai_proxy.sql` (só tabelas novas), `workspaces.Service.AIProxy`
  (credencial no lugar da chave real; revoga ao desligar), apelido `averitor-ai` na rede do ambiente, `GET /api/v1/ai/usage[/export]`
  e tela **Governança → Consumo de IA** (inclui últimas falhas com o motivo do provedor; agrupamentos minuto e chave·minuto para comparar com o TPM do provedor). Correção OpenCode: `renderOpenCode` agora emite `attachment`/`modalities`/`cost` conforme a chave (sem isso OpenCode não vê imagens nem calcula custo). Cache: preço de leitura de cache vale mesmo sem `SupportsPromptCache` (marcação só do Zoo; Foundry/DeepSeek recusa); medidor lê também `prompt_cache_hit_tokens`. Contexto do usuário: DeepSeek no Foundry (sem visão) + Fireworks (2M TPM global, ~300k por chave de área); controle de TPM (retry 429/fila) ainda não implementado, decisão pendente. Só ambientes ligados depois usam o proxy.
  Não testado com Docker, Azure/Foundry nem OpenCode reais. Faltam cotas/tetos, modelos da plataforma e aviso de chave direta (T108/T109/T112/T116/T117/T118).
- **Falta (zona de risco: mexe no caminho em produção)**: ligar o multi-tenant no `cmd/averitor/main.go` (hoje `Boot` recusa com
  `ErrMultiTenantNotReady`) e a tarefa `suspensao-apps`; fila justa entre tenants (T087); limites e vigia de 98% (default-off no
  standalone); proxy de IA (atrás de flag); web do assistente de conversão (T135/T136), sessão de suporte (migração de
  tenant) e docs finais. Só continuar com uma instância de teste para validar.
- Pendências a confirmar com servidor real: Coolify stop/start, caminhos do OpenCode, `data_path` ao importar workspaces.

## Decisões e histórico relevante

- 2026-10-20 — **Bug: "Publicando" virava "No ar" na hora e a publicação não ia ao histórico.** Causa real: o webhook do
  Gitea apontava para o endereço antigo do Averitor (o `PUBLIC_URL` mudou e o webhook não; a pessoa corrigiu no Gitea).
  O front mascarava isso: `ChatBar` mostrava a publicação **anterior** como resultado. Correção: `/publication` devolve
  `id`; a barra guarda o id antes do envio e só aceita uma publicação de id diferente; sem ela em 2 min mostra
  "não começou" (dica: webhook). Pendente relacionado: resync de webhooks ao mudar o `PUBLIC_URL` (T140).
  Testes Go aqui: rodar com `env -u GIT_CONFIG_COUNT` (o ambiente força `safe.bareRepository=explicit`).

- 2026-10-19 — **Limite de TPM no Azure Foundry (DeepSeek) estourava em Zoo Code/OpenCode.** O AGENTS.md é reenviado a
  cada chamada. O texto de `internal/prompts/blocks/` foi mantido **intacto** (procedimento validado; uma compactação
  manual foi revertida por perder detalhes); o núcleo só ganhou a regra de manter o MEMORY.md abaixo de ~6 KB. O Spec Kit
  só é instalado para `github-copilot` (`workspace-image/entrypoint.sh`; bloco do Zoo comentado). Go de teste: `~/sdk/go` (use `GOMAXPROCS=2 go test -p 1`).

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
- 2026-10-19 — **Bug: chats do Zoo Code sumiam ("novamente").** Causa raiz (provada nos logs do ambiente afetado e no código
  do code-server 1.141): o `entrypoint.sh` mesclava as extensões com `unique_by`, e a versão da imagem (3.88.0) sempre vencia a
  que o usuário atualizou (3.90.0, pasta do usuário). Na religada o code-server marcava a 3.90.0 como removida e, como não sobrava
  nenhuma versão na pasta do usuário, rodava `postUninstall`, que **apaga `globalStorage/zoocodeorganization.zoo-code` inteiro**
  (chats, `tasks/`) e o `state.vscdb` ficava novo (`__$__isNewStorageMarker`). O OOM só provocou a religada. Correção em
  `workspace-image/entrypoint.sh`: (1) `zoo-code.customStoragePath` aponta para `~/.local/share/zoo-code-storage` (fora do
  globalStorage; `averitor_move_zoo_storage` move `tasks/` e `settings/` antigos, sem sobrescrever); (2) a mescla de extensões
  passa a escolher a versão mais nova (empate: a da imagem). Guarda de regressão em `tests/contract/workspace_image_test.go`.
  Chats já apagados só voltam dos backups diários do Averitor (extrair só `tasks/`). Falta: parada graciosa do contêiner
  (`Stop` usa SIGKILL), fixar a versão do Zoo Code no Dockerfile e "restaurar só os chats" a partir de um backup.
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
- 2026-10-19 — **Recursos padrão em Configurações** (decisão da pessoa): `settings.Settings` ganhou `defaultMemoryMB`,
  `defaultCpus` e `defaultDiskMB` (de fábrica 2048/1/2048; mínimos 256 MB, 0,1 CPU, 100 MB). `recipes.ParseResourcesWith`
  completa o que a Receita deixa em branco com esses valores; usado ao ligar o ambiente (`workspaces.start`), no painel
  Operação, na medição de disco (`scheduler.DiskDeps.Settings`) e no resumo do passo "ambiente" do provisionamento.
  `ParseResources` (sem org) continua com `recipes.DefaultResources` e só valida. Vale na **próxima vez que o ambiente
  liga**. UI: seção "Recursos padrão dos ambientes" em Configurações e dica na tela da Receita.
- 2026-10-19 — **Reiniciar o app da prévia**: antes, `Preview` nunca reiniciava um app com a porta aberta, então mudar o
  `.env` não surtia efeito. Agora `Service.RestartPreview` (`POST /api/v1/my/apps/{id}/preview/restart`) encerra o grupo
  de processos do `~/.averitor/preview.pid`, libera a porta e inicia de novo; `SaveLocalEnv` reinicia sozinho se o app
  está rodando (`restarted` na resposta). Botão **Reiniciar app** na barra do editor (`ChatBar`). Só funciona com
  `start_command` na Receita. As variáveis da **publicação** (appenv) são outro fluxo e continuam exigindo **Aplicar**.
- 2026-10-19 — **Chromium na imagem e regra "sempre testar com cenários reais"** (decisão da pessoa):
  - `workspace-image/Dockerfile.base`: Chromium + chromedriver do Debian (amd64/arm64), fontes, `pytest`/`playwright`/`selenium`
    (pip), `chromium-averitor.conf` (`--no-sandbox --headless=new --disable-gpu`), links `google-chrome`, `google-chrome-stable`
    e `/opt/google/chrome/chrome` (o `channel: 'chrome'` do Playwright acha), e variáveis `CHROME_BIN`, `CHROMEDRIVER_PATH`,
    `PUPPETEER_*` e `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD`. Vale para as imagens code-server e OpenCode (partem da base).
    Validado **fora do Docker**, nesta máquina Debian 12 (mesma base): `chromium --dump-dom`, screenshot, Playwright
    Node e Python (`channel: chrome`) e Selenium com chromedriver funcionaram; sem o `--no-sandbox` o Chromium não abre.
    **A imagem em si não foi construída** (sem Docker aqui): confirmar no CI `workspace-image.yml`. A base cresce ~0,6 GB.
  - Regra: chave i18n `agents.tests` (pt-BR e en-US) aplicada por `workspaces.WithTestRules` em **todo** AGENTS.md (antes o
    apêndice só ia para agentes de conversa; Zoo Code/Copilot e Receitas de texto livre ficariam sem). `core.md` e as
    stacks `streamlit` e `react` também orientam testes no navegador. `safeAllowed` ganhou `pytest`, `npx playwright`,
    `npx vitest`, `chromium --headless` e `chromedriver` (sem pedir aprovação). Vale para os ambientes existentes na
    próxima vez que ligarem (o AGENTS.md é reaplicado a cada start); a imagem nova só chega quando for publicada.
- 2026-10-19 — **Testes em todas as camadas** (decisão da pessoa: "rodar tudo"):
  - **CI** `.github/workflows/tests.yml`: jobs `web` (lint, build, vitest), `go` (gofmt, vet, test), `go-docker`
    (`TEST_DOCKER=1`; **ainda não rodou no GitHub**, por isso `continue-on-error`) e `e2e` (Playwright).
  - **Suíte remota** `tests/remote/` (contra uma instância instalada, ex. a VPS de testes): ver o README dela.
    Variáveis (só nomes): `AVERITOR_TEST_URL`, `AVERITOR_TEST_BOOTSTRAP_TOKEN` (ou `AVERITOR_TEST_SESSION_COOKIE`),
    `AVERITOR_TEST_MUTATE`, `AVERITOR_TEST_APP_ID`. Sem URL, tudo é ignorado. Testada só contra um servidor imitado
    (`harness_test.go`): **ainda não rodou numa instância real**. O token do primeiro acesso deixa de valer depois do
    primeiro login por provedor. A pessoa preenche as variáveis pelo botão **Variáveis** (nunca no chat).
  - **E2E**: 21 specs já falhavam em `origin/main` (interface redesenhada: título "Apps", ações no menu "Mais ações",
    seletor de idioma por pessoa, `AccessView` com `domains`/`canDomain`, `prompt-blocks` sem mock, marca no
    menu lateral, edição de arquivos iniciais removida da Receita). Corrigidos os testes; 3 removidos (editor de
    arquivos iniciais, decisão de produto do commit `ea9c464`). Novos: Reiniciar app e Recursos padrão.
  - **Go**: 4 testes de prévia estavam quebrados por dois motivos de teste (a sonda HTTP não tinha gancho e o
    `localRuntime` interceptava o comando de início, que cita `/proc/net/tcp`). Adicionado `Service.Speaks`
    (gancho opcional, como `Probe`) e ajustado o `localRuntime`.
  - Ambiente: o Chromium do Playwright está em `~/.cache/ms-playwright` e as bibliotecas vieram de
    `npx playwright install-deps chromium` (apt, **não persistem** se o sistema for refeito: rode de novo).
- 2026-10-19 — **Painel do botão Publicar** (`web/src/components/ChatBar.ts`): mostra "Commits incluídos: N" com os
  assuntos dos 5 mais recentes (`COMMITS_SHOWN`, o resto vira "… e mais N") e, se houver, a linha das alterações sem
  commit; os arquivos ficam numa seção `<details>` fechada, "Arquivos alterados (N)", com rolagem (140 px). API
  `GET /my/apps/{id}/changes` ganhou `commits` (assuntos, até 50) e `loose`.
- 2026-10-19 — **Painel Operação** (`web/src/pages/OperationsPage.ts`): cada app mostra memória, CPU e disco, cada um
  com barra proporcional ao limite da Receita. API: novo campo `memLimitBytes` em `/api/v1/operations`.
- O aviso `could not read Username for 'https://gitea...'` no log do ambiente é esperado no primeiro boot (o token
  `~/.averitor/git-token` só é gravado depois que o contêiner sobe); não é a causa do bug acima.

## Integrações (ver [docs/integracoes.md](docs/integracoes.md))

Gitea ou GitHub (origem), Coolify (publicação), OIDC (login), modelo de IA compatível com OpenAI, Docker via
`docker-socket-proxy`, gateway opcional para apps publicados.

## Variáveis de ambiente (só nomes)

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC).
Opcionais: `AI_PROXY`, `AI_PROXY_ADDR`, `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `PROVISION_CONCURRENCY`, `START_CONCURRENCY`,
`STOP_CONCURRENCY`, `DATA_DIR`, `DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE`, `WORKSPACE_IMAGE_OPENCODE`,
`ENABLE_AGENTS`, `WORKSPACE_UID`. Gateway: `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`,
`CERT_RESOLVER`, `INSTANCE`, `GATEWAY_CONTROL_URL`, `GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`,
`GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR`. Descrição completa em [deploy/README.md](deploy/README.md).

## O que falta fazer

- Validado em 2026-10-19 (limite de memória do ambiente em ~2 GB): **toda a bateria passa** — Go (`go vet` e
  `go test ./cmd/... ./internal/... ./tests/...`), web (`lint`, `build`, `vitest`) e e2e (88 testes). Notas abaixo.
- Para rodar os testes de integração aqui: o ambiente injeta `GIT_CONFIG_COUNT` (safe.bareRepository=explicit), o que
  quebra os testes `TestSave*`; use `env -u GIT_CONFIG_COUNT go test ...`. O compilador do Go precisa de ~1,5 GB:
  com 1 GiB o `modernc.org/sqlite` é morto por falta de memória.
- Rodar a suíte remota na VPS de testes (aguardando a pessoa preencher as variáveis em **Variáveis**) e ajustar o que
  a instância real responder diferente do servidor imitado.
- Publicar a imagem nova (workflow `workspace-image.yml`, dispara em mudanças de `workspace-image/`), conferir o tamanho e que
  o Chromium abre dentro de um ambiente de verdade (com `CapDrop ALL`) e que cabe na memória.
- Ver o primeiro resultado do CI no GitHub (principalmente `go-docker`) e tirar o `continue-on-error` quando estabilizar.
- Decidir se "Reiniciar app" deve existir também na tela de Pré-visualizar.
- Subir a memória das Receitas existentes que gravaram 1024 MB.
- Decidir com a pessoa se `docs/` ganha mais conteúdo (os arquivos `agents-exemplo.md`, `providers.md`,
  `recipe-prompts.md` e `release-checklist.md` já existiam e foram mantidos).

## Documentação

`README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md` (criados em 2026-10-19), além dos
arquivos anteriores de `docs/` e das specs em `specs/`.
