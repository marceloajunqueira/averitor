# MEMORY.md — Averitor

Memória persistente do projeto. Leia primeiro ao abrir uma sessão; atualize a cada mudança relevante.

> **Manutenção (obrigatória):** este arquivo é lido a cada sessão e consome tokens. Mantenha-o abaixo de ~6 KB; ao passar
> disso, condense o histórico (o antigo está em [docs/historico-decisoes.md](docs/historico-decisoes.md)), apague o que já está
> no código/docs/Git e preserve decisões de negócio, variáveis, pendências e armadilhas.

## O que o app faz

Plataforma de governança de workspaces, vendida como SaaS: o admin cria **Receitas**; cada **área** da empresa ganha apps com
repositório (Gitea/GitHub), ambiente de edição com IA no navegador (contêiner Docker por app) e publicação (Coolify, gateway opcional).
O código é da empresa. Detalhes: [docs/requisitos.md](docs/requisitos.md), specs em `specs/001..004`.

- Go (`cmd/averitor`, `internal/*`), frontend em `web/` (embutido), imagem do ambiente em `workspace-image/`, instalação em `deploy/`.
- Agentes: Zoo Code, GitHub Copilot e OpenCode (`ENABLE_AGENTS=opencode`). Meta: menos de 512 MB (`tests/memory`).
- Esta pasta é o **código da plataforma** (não o modelo React/Express do AGENTS.md). Go de teste:
  `export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`; sem gcc (nada de `-race`); testes de
  `tests/integration` pedem `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`.

## Fluxo com a pessoa

- Regra fixa: **tudo novo é aditivo e seguro para as 5 instâncias standalone atuais.** "Publicar alterações" empurra `HEAD` para
  `origin/main` e a instância de teste atualiza sozinha; eu nunca faço `git push`, só commits locais (com o trailer Co-authored-by).
- Tag atual: **`v2026.10.21`** (local; a pessoa envia) = última versão validada antes do multi-tenant (`4416d5b`).
- Ordem combinada: testar o multi-tenant na instância de teste, depois migrar as outras (convertendo cada uma ou com
  `tenant import-installation`).

## Spec 004 — Multi-tenant (branch `004-multi-tenant-central`; progresso em `specs/004-.../tasks.md`)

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

## Instâncias e novidades recentes (2026-10-26)

- Instância de **teste** (dev, deploy da `main`): já convertida para multi-tenant (central `test-averitor.marcelojunqueira.com.br`, tenants
  `avt1`/`avt2`; central em Google, tenant em GitHub; Coolify com Domains por host e certificado Let's Encrypt HTTP-01). Instância **antiga** (outro
  servidor, Cloudflare sem gateway) segue **sempre standalone** na tag `v2026.10.21`; atualizar para a `main` é aditivo (migrações tenant 0026 e
  platform 0004; reverter a imagem para a tag funciona, o migrador ignora migrações a mais).
- **Memória e disco por app** (`apps.memory_mb/disk_mb`, `PUT /api/v1/apps/{id}/resources`, guarda Platform = admin só no standalone; vale no próximo start).
- **Cloudflare Access**: a integração ganhou `allowedEmailDomains` (opção "Aberto para o domínio"); `cmd/averitor/access_domains.go` escolhe a fonte.
- O compose **não** tem etiquetas do Traefik para tenants: o Coolify não substitui `${VAR}` em etiquetas (vira texto literal); o roteador de curinga vai em
  *Dynamic Configurations* (ver README). Coolify: Domains separados por vírgula **sem espaço**; túnel Cloudflare ativo no DNS (nuvem laranja) quebra o ACME.
- **Spec 005 (hosts de ambientes)**: `specs/005-workspace-hosts/` com spec e esclarecimentos prontos (meta 10 hosts sem limite rígido, trava de segurança em %
  por host, servidor local desativável, host "perdido" com recriação a partir do Git, backups no próprio host); falta `/speckit-plan` e `/speckit-tasks`.

## Contexto de negócio (IA)

DeepSeek-V4.1-Flash no Azure Foundry (sem visão) + Fireworks (2M TPM global, ~300k por chave de área). Decidido: **sem** controle de
TPM no proxy (só medir). O preço de leitura de cache da chave vale mesmo sem a marcação de cache (o Foundry recusa a marcação).

## Variáveis de ambiente (só nomes; descrição em [deploy/README.md](deploy/README.md))

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC). Multi-tenant: `AVERITOR_MODE`,
`TENANT_DOMAIN`, `SUPER_ADMIN_EMAILS`, `TENANT_DB_OPEN`, `PORTAL_UPSTREAM`. Opcionais: `AI_PROXY`, `AI_PROXY_ADDR`, `OIDC_*`,
`*_CONCURRENCY`, `DATA_DIR`, `DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE[_OPENCODE]`, `ENABLE_AGENTS`, `WORKSPACE_UID`,
`SERVER_PROTECT_PERCENT`. Gateway: `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`,
`GATEWAY_CONTROL_URL`, `GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`, `GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR`.
Testes remotos (`tests/remote`): `AVERITOR_TEST_URL`, `AVERITOR_TEST_SESSION_COOKIE`, `AVERITOR_TEST_MUTATE`, `AVERITOR_TEST_APP_ID`
(a pessoa preenche em **Variáveis**; ao terminar, ela deve sair da sessão e apagar o cookie).

## Armadilhas

- `ctx` sem tenant falha no banco roteado de propósito: todo trabalho em segundo plano precisa de `orgctx.With(ctx, tenantID)`.
- O portal devolve o SPA para qualquer GET desconhecido: testes checam o conteúdo, não o status.
- Mudança nas Receitas/AGENTS.md vale na próxima vez que o ambiente liga; só ambientes ligados depois usam o proxy de IA.
- Não criar arquivo e rodar comando dependente na mesma leva paralela; não usar `pkill`.

## Integrações e documentação

Gitea/GitHub (origem), Coolify (publicação), OIDC (login), IA compatível com OpenAI, Docker via `docker-socket-proxy`, gateway opcional
([docs/integracoes.md](docs/integracoes.md)). Docs: `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`,
`docs/roteiro-multi-tenant.md`, `docs/historico-decisoes.md`, `deploy/README.md`, specs em `specs/`.
