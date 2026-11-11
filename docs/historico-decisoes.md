# Histórico de decisões e correções

Movido do MEMORY.md (que deve ficar curto). Mais novo primeiro.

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
- 2026-11-11 — **Filtros, consumo na barra e Operação**: filtros de `AppsPage` em `sessionStorage` (`averitor.apps.filters`);
  `GET /api/v1/my/apps/{id}/usage` (`workspaces.Service.Usage`, exige acesso ao app) alimenta o balão de memória/disco do
  `chat-bar`; Operação separa ligados (`running`/`starting`) de desligados e ordena por memória por padrão.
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

## Spec 004 — estado detalhado em 2026-10-26 (movido do MEMORY.md)

- **Publicado:** bancos por tenant + `platform.db`, migração do legado, chaves por tenant, modo standalone, **proxy de IA** atrás de
  `AI_PROXY=1` (consumo por app/pessoa/chave/minuto, diagnóstico de 429, cache do DeepSeek via preço de leitura), correção do OpenCode
  (`attachment`/`modalities`/`cost`).
- **Feito, ainda não publicado (commits locais após `4416d5b`): o modo multi-tenant sobe de verdade.** `platform.Boot` + `bootMulti`
  (migração com falha vira `migration_failed` sem derrubar os outros); `cmd/averitor/main.go` escolhe central ou tenant pelo Host
  (`api.HostDispatch`), tarefas por tenant (`RegisterPerTenant` + `platform.JobRecorder`/`job_runs`), `Runtime.PublicURL/SecretKey/HookKeys`
  por tenant (login, webhooks, GitHub App; o tenant vindo do standalone aceita também a chave antiga nos webhooks), contexto do tenant em
  tudo que roda em segundo plano, snapshot do gateway unido (`gatewayFetch`; rota com `Console` = portal do tenant; `PORTAL_UPSTREAM`
  opcional), proxy de IA por prefixo de tenant, `GET /api/v1/central/jobs`, **sessão de suporte** (ticket 120 s, vence em 30 min parado/4 h;
  usuário virtual `kind='support'`; auditoria `via_support`; botão na central), `convert-to-multi-tenant` liberado (`MultiTenantSupported=true`).
  Conversão **encerra as sessões** (cookie é por host): todos entram de novo.
- **Compose:** `AVERITOR_MODE` e `TENANT_DOMAIN` com padrão `auto` (o Coolify trata variável em branco como obrigatória), `AI_PROXY` padrão `0`.
- **Testes reais:** `tests/memory/multi_tenant_boot_test.go` sobe o binário (Docker imitado): isolamento, convite, suporte, suspensão,
  tarefas por tenant e conversão de uma instalação legada. **Não testado:** Docker/Coolify/OIDC/DNS reais — roteiro em
  [docs/roteiro-multi-tenant.md](docs/roteiro-multi-tenant.md).
- **Falta (fatia seguinte):** limites/planos/vigia 98% (T092–T104), fila justa (T086–T091), operação global com tela (T079–T085), cota de IA da
  plataforma (T108–T120), backup/exportação por tenant e tela de jobs (T121–T132), assistente de conversão na web (T135/T136),
  relatório de importação (T143), `suspensao-apps` repetindo a parada (T069), retenções da plataforma (T146), medição de memória com
  50 tenants (T148), revisão de segurança (T150). Em multi-tenant ainda não há limite por tenant.
- Pendências com servidor real: Coolify stop/start, caminhos do OpenCode, Docker/Azure/Foundry, apelido `averitor-ai`.

## 2026-10-27 — Isolamento do OpenCode no navegador

- **Bug:** a conversa de um ambiente aparecia em outro. Causa: todos os ambientes do portal estão na mesma origem (`/w/{slug}/`) e o shim
  faz a interface ver a raiz; para o OpenCode 1.18 todos são o mesmo "servidor" (`/server/<base64 da origem>/...`) e a lista de projetos,
  a última sessão, os rascunhos (IndexedDB `opencode-drafts`) e o layout ficavam compartilhados no `localStorage`/IndexedDB.
- **Correção:** `internal/proxy/chatshim.js` troca `localStorage`/`sessionStorage` por versões com prefixo `averitor:<appId>:` e prefixa os
  nomes de banco do IndexedDB; `rewriteChat` recebe o ID do app (não o slug, que pode ser reaproveitado). O estado no servidor já era por
  app (`/data/workspaces/{appId}/home`, persistente). Dados antigos sem prefixo ficam no navegador sem uso (as conversas estão no servidor).
- **Testes:** `internal/proxy/chat_test.go`, `tests/e2e/chat_isolation.spec.ts` (sonda + OpenCode real com `OPENCODE_BIN`).

---

## Arquivado do MEMORY.md em 2026-10-27 (ao concluir a spec 006)

## Spec 005 — Hosts de ambientes (`specs/005-workspace-hosts/`; implementada, falta validar com servidores reais)

- Ambientes podem rodar em outros servidores Docker; a central guarda o painel. Agente `averitor agent` (mesma imagem, `deploy/compose.agent.yaml`),
  API HTTPS com token por host; sem SSH/VPN. Proxy de IA alcançado por `AI_PROXY_PUBLIC_URL` (domínio no Coolify → 8090). Pacote `internal/wshosts`
  (`Router` implementa as interfaces estreitas do runtime; sem colocação = servidor local). Sem host remoto o comportamento é o de sempre (FR-004).
- Decisões: capacidade por reserva (memória = Σ limites dos ligados ≤ `SERVER_PROTECT_PERCENT`% do total, padrão 90, por host); host perdido recria
  do Git; backups no próprio host; mover = cópia conferida (arquivos/bytes/sha256) e a origem só some após confirmação; versão incompatível = só para de receber.
- Medido (`tests/memory/hosts_test.go`): rodada de saúde com 40 hosts falsos ≈ 17 ms (proporcional); agente ≈ 21 MB RSS (orçamento 50 MB).
- **Pendências:** gate T004 (Traefik do Coolify repassa WebSocket/streaming ao agente?), T083 (validação manual com 2 VPS, `quickstart.md`), testes
  T045/T047/T049/T034/T056, botão de atualizar imagem por host. Não colocar ambientes reais em host remoto antes disso.

## Migração para a central (2026-10-27, feita)

- Central `averitor.marcelojunqueira.com.br` (`TENANT_DOMAIN=marcelojunqueira.com.br`, multi-tenant) recebeu por `tenant import-installation` os tenants
  **growth, benati e dev** (mesmos endereços de antes). Os apps antigos ficam **parados, não apagados**, por alguns dias (caminho de volta); depois,
  remover do Coolify. Backups dos bancos de origem em `/root/backups` do servidor. A instância `test-averitor` ficou de fora.
- Este ambiente de edição (dev) **agora roda dentro da central**, não mais no app Dev antigo.
- Armadilhas: o tenant só nasce como `<slug>.<TENANT_DOMAIN>` (para manter os endereços, `TENANT_DOMAIN` = domínio-pai); importar como root (`--user 0`) e
  devolver o dono (`chown 10001`) de `platform.db*`/`tenants`; o **Stop do Coolify remove o contêiner** (a `SECRET_KEY` vem do `.env` do Coolify ou de
  arquivo); depois de um redeploy a etiqueta `averitor:latest` pode sumir (usar o **ID** da imagem); a origem precisa estar parada e sem `-wal` pendente;
  sockets nas pastas dos ambientes (`code-server-ipc.sock`) eram recusados (corrigido em `e77268d`); `docker run … alpine chown x*` sem `sh -c` não expande `*`.
- Pendente: tirar os domínios dos apps antigos no Coolify quando confirmado; Cloudflare/webhooks conferidos só no Growth e no Benati.

## Instâncias e novidades (2026-10-26)

- Instância de **teste** (`test-averitor…`, deploy da `main`) já é multi-tenant (tenants `avt1`/`avt2`). A instância **antiga** segue standalone na tag
  `v2026.10.21`; atualizar para a `main` é aditivo e reverter a imagem funciona.
- **Memória e disco por app** (`PUT /api/v1/apps/{id}/resources`, vale no próximo start); **Cloudflare Access** com `allowedEmailDomains`.
- Coolify: o compose **não** leva etiquetas do Traefik para tenants (`${VAR}` vira texto literal; roteador curinga em *Dynamic Configurations*);
  Domains separados por vírgula **sem espaço**; nuvem laranja do Cloudflare no DNS quebra o ACME.

## Spec 006 — detalhes (movido do MEMORY.md em 2026-11-03)

- **006 servidor por tenant, cota e Operação da central** (`specs/006-tenant-hosts-quotas/`; implementada e testada com Docker/agentes falsos):
  - Multi-tenant: o servidor é do **tenant** (`tenants.host_id`; nulo = local), escolhido na criação; `Placer.PerTenant` só usa o servidor do tenant;
    as regras permitir/exclusivo e o mover por ambiente só existem no standalone. **Mover o tenant** (`wshosts.TenantMoveService`): uma por vez
    na central, fila, desliga os ambientes e eles **ficam desligados**, copia dados **e backups** (agente com `copy-kind`), troca atômica, limpeza
    só com confirmação; reatribuir só com servidor `lost`. Tenant em movimentação = `tenant.moving` (ligar/criar/suspender/remover).
  - **Cota** (`internal/tenantlimits`): memória/CPU **reservadas**, disco **medido** (a cada 30 s; recusa com medido ≥ limite), ambientes ligados e
    apps criados; admissão na mesma transação de `reserve` e no `Guard.AdmitCreate`; alertas 80/100 (tenant e central) e sobrealocação (aviso).
  - **Operação da central** (`/central/operations`, histórico de 24 h em `host_samples`, 7 dias de retenção; alerta `server_capacity`); a Operação
    do **tenant** mostra a cota e nunca o servidor; menu lateral na central; lista de tenants com medidores.
  - **`AGENT_ALLOW_CIDR`** (agente, opcional): origem fora da lista = `403 origin_forbidden` antes do token; `AGENT_TRUSTED_PROXIES` limita quem pode
    informar a origem por `X-Forwarded-For` (padrão: qualquer par privado). Revisão de código da 006 corrigiu: remover servidor com histórico de
    movimentação, corrida Cancel×worker, mover ambiente com agente sem `copy-kind`.
  - Validado (2026-10-27): suíte Go completa, vitest 85, Playwright 156, `tests/memory` verdes. **T095 (validação manual com servidores reais, `quickstart.md`) ainda pendente.**
  - Números (SC-010): central com 20 tenants/11 hosts + mover 6 GB pelo pipe = heap +2 MB, RSS 17 MB; lista de 50 tenants < 2 s.
  - Desvios: `tenantview.go` virou `Views` do `tenantlimits` + ordenação no handler; o alerta do admin do tenant se desduplica por tipo (não por
    limite); T020/T021 cobertos por testes de API e de integração com fakes. **Não testado contra servidores reais nem Coolify.**

## 2026-11-04 — Backups menores

- **Problema:** `/data/backups` com 35 GB contra ~13,5 GB de dados: cada backup diário (7 dias) compactava a home inteira, caches inclusos.
- **Decisão:** o `tar` do backup exclui `.cache`, `.config/chromium*` e `.local/share/code-server/User/History` (`backupExcludes`). Conversas
  (`.copilot`, `.local/share/opencode`), `.local/apt`, `.ssh` e código continuam. Não houve migração: backups já feitos ficam como estão.
- **Teste:** `internal/runtime/docker/backup_test.go` (tar real sobre uma árvore de exemplo).

## 2026-11-04 — Backup dos apps publicados (implementado na spec 007)

- **Lacuna:** os backups cobriam os ambientes de edição e o próprio Averitor; os dados que o app publicado grava em execução (volume no Coolify,
  SQLite, uploads) não tinham backup. O backup do Coolify salva a imagem, não os volumes, e não envia ao Google Drive.
- **Decisão original (superada):** o Averitor não copiaria os dados e orquestraria o Coolify (storage mounts agendados). Abandonada: o Coolify não
  restaura pelo painel, não guarda no Drive e o resultado não é cifrado. A spec 007 (`specs/007-published-app-backup`) faz o Averitor copiar.
- **Decisão (spec 007):** só **Coolify no mesmo servidor** (um contêiner auxiliar efêmero, sem rede, monta o volume pelo Docker já exposto pelo
  proxy: só `CONTAINERS` e `POST`, nada de `/volumes`); em outro servidor ficam só as variáveis. Backup sem parar o app (consistente a falhas),
  cifrado com chave por tenant (`.avpub`), restauração que espelha as variáveis e pede confirmação com o plano (sem valores). Limite de 5 GB por app
  (exceções por tenant/app) que bloqueia ligar/reiniciar/republicar **pelo Averitor**. Monitoramento de memória/CPU/armazenamento na Operação.
  Layout de pastas `workspaces/`, `apps/` e raiz do Averitor, com a pasta do slug no multi-tenant e migração dos backups antigos. Detalhes:
  `specs/007-published-app-backup/research.md`.
- **Limitação registrada (R7):** o deploy que o próprio Coolify faz ao receber o push do Gitea **não passa pelo Averitor** e portanto não é
  bloqueado pelo limite de volumes; só o que o Averitor dispara (publicar, reiniciar, ligar, variáveis, ativar tenant) é recusado.
- **S3:** envios acima de 2 GiB passaram a usar multipart (partes de 128 MiB em fluxo), porque um app de 5 GB gera um arquivo maior que o PUT
  simples de AWS/R2/B2.
- **Pendente:** validar com um Coolify real (rótulos dos contêineres de Dockerfile e de compose, deriva das variáveis), Drive/S3 reais com a migração
  do layout e o agente da spec 005; medir a latência do app durante o backup (≤ +20%). Ver `MEMORY.md`.

## 2026-11-04 — Detalhe dos backups (movido do MEMORY.md)

- **Backups dos apps + externo** (2026-11-03; **só validado contra fakes** de Drive/S3/agente): Governança → Backups (`backups.Service.Overview`), conexão `kind=backup` (`gdrive`|`s3`; migrações 0027/0028), `internal/offsite`, settings `backupStorage` (local|external|both) + `backupConnectionId`, Configurações com abas (`?tab=`). Decisões: pre-restore só local; app excluído não apaga o externo; envio falho mantém o local e alerta. Drive: pasta usada direto + subpasta por app; conta de serviço não grava em Meu Drive (quota); login Google em `google_drive_handlers.go` (OAuth em modo Teste expira em 7 dias; app público exige verificação) — S3/B2/R2 é o caminho recomendado. Pendência: validar com Drive/S3 reais e agente real.

- **Backup do próprio Averitor** (2026-11-04): `internal/instancebackup` (tar.gz cifrado AES-GCM chunked, `.tar.gz.enc`, `VACUUM INTO`, manifesto sha256; `Restore` offline). Job `backup-averitor`. Standalone segue as settings dos apps (`StandaloneSettings`); multi tem config própria em `platform_settings.instance_backup` + `connections` em `platform.db` (migração platformdb 0007), menu **Backup** na central (`/central/backup`, `central-backup-page`), API `/api/v1/instance-backups` (standalone) e `/api/v1/central/backup/*`. CLI `averitor restore <arq> [--data-dir] [--force]` (usa SECRET_KEY). Painel `instance-backup-panel` (some se 404). Validado só com fakes de Drive/S3. SECRET_KEY deve ser guardada fora do servidor.

- **Averitor Padrão** (2026-11-04): "local" virou "Averitor Padrão". Standalone = pasta do servidor; multi: a central escolhe (menu Backup) pasta ou integração da central (`platform_settings.default_backup`, `instancebackup.TenantStandard` → `backups.Service.Default`), com `offsite.Scoped` (subpasta Drive/prefixo S3 por tenant id) e `offsite.Fan` (grava em vários destinos lendo o arquivo uma vez; Padrão + própria). `destination.storage` é o efetivo (onde os arquivos vão). Trocar o Padrão não move backups antigos. Rota `PUT /api/v1/central/backup/default`.

- **Backup de apps publicados** (`specs/007-published-app-backup/`: spec, plano e tarefas T001–T053 prontos e analisados; **sem código ainda**): copia volumes persistentes + variáveis do Coolify (só no **mesmo servidor**; servidor remoto fica para depois) de apps com publicação gerenciada, e mostra consumo (armazenamento/memória/CPU) na Operação. Decisões: sem pausa no backup, arquivo `.avpub` cifrado com chave **por tenant**, restauração espelha variáveis, só administradores, ligado por padrão, limite de volumes 5 GB/app (global + exceções por tenant/app; só super admin/admin da instalação sobe; bloqueia ligar/reiniciar/republicar **pelo Averitor**, não o deploy direto do Coolify), layout `workspaces/`, `apps/` e raiz para o do Averitor (externo: pasta do slug do tenant; local sem pasta de tenant) com migração por destino, agente antigo compatível, histórico 90 dias. Próximo: `/speckit-implement` (MVP = Fases 1–2 + US1 + US2); validar com Coolify/Drive/S3/agente reais (T053).

## 2026-11-04 — Armadilhas de teste e portal (movidas do MEMORY.md)

- Não criar arquivo e rodar comando dependente na mesma leva paralela; não usar `pkill`; `gofmt -w` depois de patches em Python.
- Ambientes do portal dividem a origem (`/w/{slug}/`): todo armazenamento do navegador dos agentes de conversa passa pelo prefixo `averitor:<appId>:`.
- Testes web: o primeiro `md-outlined-text-field` da página do tenant deve ser o do diálogo (o diálogo é renderizado antes dos cards).
- `getByText('No backup externo')` no Playwright também acha a opção do select: use `.stat .label`.
