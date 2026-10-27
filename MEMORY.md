# MEMORY.md — Averitor

Memória persistente do projeto. Leia primeiro ao abrir uma sessão; atualize a cada mudança relevante.

> **Manutenção (obrigatória):** mantenha abaixo de ~6 KB; ao passar disso, condense o histórico (o antigo está em
> [docs/historico-decisoes.md](docs/historico-decisoes.md)), apague o que já está no código/docs/Git e preserve decisões de negócio,
> variáveis, pendências e armadilhas.

## O que o app faz

Plataforma de governança de workspaces, vendida como SaaS: o admin cria **Receitas**; cada **área** da empresa ganha apps com repositório
(Gitea/GitHub), ambiente de edição com IA no navegador (contêiner Docker por app) e publicação (Coolify, gateway opcional). O código é da
empresa. Detalhes: [docs/requisitos.md](docs/requisitos.md), specs em `specs/001..006`.

- Go (`cmd/averitor`, `internal/*`), frontend em `web/` (embutido), imagem do ambiente em `workspace-image/`, instalação em `deploy/`.
- Agentes: Zoo Code, GitHub Copilot e OpenCode (`ENABLE_AGENTS=opencode`). Meta: menos de 512 MB (`tests/memory`).
- Esta pasta é o **código da plataforma** (não o modelo React/Express do AGENTS.md). Go de teste:
  `export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`; sem gcc (nada de `-race`); `tests/integration`
  pede `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`. Web: `cd web && npx tsc --noEmit && npx vitest run &&
  node scripts/i18n-lint.mjs`; e2e: `cd tests/e2e && npx playwright test`.

## Fluxo com a pessoa

- Regra fixa: **tudo novo é aditivo e seguro para standalone e para multi-tenant sem servidores remotos.** "Publicar alterações" empurra `HEAD`
  para `origin/main`; eu nunca faço `git push`, só commits locais (com o trailer Co-authored-by). Tag `v2026.10.21` = última versão pré-multi-tenant.
- Produção: a central (`averitor.marcelojunqueira.com.br`, multi-tenant) já hospeda **growth, benati e dev** (importados em 2026-10-27; os apps
  antigos ficam parados no Coolify por alguns dias como caminho de volta). Este ambiente roda **dentro da central**. Detalhes e armadilhas da
  migração em `docs/historico-decisoes.md`.

## Specs

- **004 multi-tenant** (publicado): bancos por tenant + `platform.db`, central e portais por Host, proxy de IA, suporte, conversão e import.
  Falta: planos por tenant, fila justa, cota de IA da plataforma, medição com 50 tenants, revisão de segurança.
- **005 hosts de ambientes** (implementada; falta validar com servidores reais): agente `averitor agent` por HTTPS com token, reserva de memória
  por servidor (`SERVER_PROTECT_PERCENT`), perdido recria do Git, mover = cópia conferida + limpeza com confirmação. **Pendências:** gate T004
  (Traefik do Coolify repassa WebSocket/streaming ao agente?) e T083 (validação manual com 2 VPS). **Não colocar ambientes reais em servidor
  remoto antes disso.**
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

## Contexto de negócio (IA)

DeepSeek-V4.1-Flash no Azure Foundry (sem visão) + Fireworks (2M TPM global, ~300k por chave de área). Decidido: **sem** controle de TPM no proxy
(só medir). O preço de leitura de cache da chave vale mesmo sem a marcação de cache.

## Variáveis de ambiente (só nomes; descrição em [deploy/README.md](deploy/README.md))

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC). Multi-tenant: `AVERITOR_MODE`, `TENANT_DOMAIN`,
`SUPER_ADMIN_EMAILS`, `TENANT_DB_OPEN`, `PORTAL_UPSTREAM`. Opcionais: `AI_PROXY`, `AI_PROXY_ADDR`, `OIDC_*`, `*_CONCURRENCY`, `DATA_DIR`,
`DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE[_OPENCODE]`, `ENABLE_AGENTS`, `WORKSPACE_UID`, `SERVER_PROTECT_PERCENT`, `AI_PROXY_PUBLIC_URL`,
`HOSTS_HEALTH_INTERVAL|FAIL_THRESHOLD|RECONCILE_INTERVAL|WORKERS`; agente: `AGENT_TOKEN`, `AGENT_ALLOW_CIDR`, `AGENT_TRUSTED_PROXIES`, `AI_UPSTREAM`, `AGENT_LISTEN`,
`AI_FORWARD_ADDR`. Gateway: `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`, `GATEWAY_CONTROL_URL`,
`GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`, `GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR`. Testes remotos (`tests/remote`): `AVERITOR_TEST_URL`,
`AVERITOR_TEST_SESSION_COOKIE`, `AVERITOR_TEST_MUTATE`, `AVERITOR_TEST_APP_ID` (a pessoa preenche em **Variáveis** e apaga o cookie ao terminar).

## Armadilhas

- `ctx` sem tenant falha no banco roteado de propósito: todo trabalho em segundo plano precisa de `orgctx.With(ctx, tenantID)`.
- O portal devolve o SPA para qualquer GET desconhecido: testes checam o conteúdo, não o status.
- Mudança nas Receitas/AGENTS.md vale na próxima vez que o ambiente liga; só ambientes ligados depois usam o proxy de IA.
- Não criar arquivo e rodar comando dependente na mesma leva paralela; não usar `pkill`; `gofmt -w` depois de patches em Python.
- Ambientes do portal dividem a origem (`/w/{slug}/`): todo armazenamento do navegador dos agentes de conversa passa pelo prefixo `averitor:<appId>:`.
- Coolify: o compose **não** leva etiquetas do Traefik para tenants; Domains separados por vírgula **sem espaço**; nuvem laranja do Cloudflare quebra o ACME.
- Testes web: o primeiro `md-outlined-text-field` da página do tenant deve ser o do diálogo (o diálogo é renderizado antes dos cards).

## Integrações e documentação

Gitea/GitHub (origem), Coolify (publicação), OIDC (login), IA compatível com OpenAI, Docker via `docker-socket-proxy`, gateway opcional
([docs/integracoes.md](docs/integracoes.md)). Docs: `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`,
`docs/roteiro-multi-tenant.md`, `docs/historico-decisoes.md`, `deploy/README.md`, specs em `specs/`.
