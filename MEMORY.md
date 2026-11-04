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
- **006 servidor por tenant, cota e Operação da central** (`specs/006-tenant-hosts-quotas/`; implementada, testada com Docker/agentes falsos): servidor
  é do **tenant** (`tenants.host_id`), mover o tenant (fila, ambientes ficam desligados, dados **e backups**), cota em `internal/tenantlimits`,
  Operação da central (`/central/operations`), `AGENT_ALLOW_CIDR`. **T095 (validação com servidores reais) pendente.** Detalhes em `docs/historico-decisoes.md`.

- **Backups dos apps + externo** (2026-11-03; **só validado contra fakes** de Drive/S3/agente): Governança → Backups (`backups.Service.Overview`), conexão `kind=backup` (`gdrive`|`s3`; migrações 0027/0028), `internal/offsite`, settings `backupStorage` (local|external|both) + `backupConnectionId`, Configurações com abas (`?tab=`). Decisões: pre-restore só local; app excluído não apaga o externo; envio falho mantém o local e alerta. Drive: pasta usada direto + subpasta por app; conta de serviço não grava em Meu Drive (quota); login Google em `google_drive_handlers.go` (OAuth em modo Teste expira em 7 dias; app público exige verificação) — S3/B2/R2 é o caminho recomendado. Pendência: validar com Drive/S3 reais e agente real.

- **Backup do próprio Averitor** (2026-11-04): `internal/instancebackup` (tar.gz cifrado AES-GCM chunked, `.tar.gz.enc`, `VACUUM INTO`, manifesto sha256; `Restore` offline). Job `backup-averitor`. Standalone segue as settings dos apps (`StandaloneSettings`); multi tem config própria em `platform_settings.instance_backup` + `connections` em `platform.db` (migração platformdb 0007), menu **Backup** na central (`/central/backup`, `central-backup-page`), API `/api/v1/instance-backups` (standalone) e `/api/v1/central/backup/*`. CLI `averitor restore <arq> [--data-dir] [--force]` (usa SECRET_KEY). Painel `instance-backup-panel` (some se 404). Validado só com fakes de Drive/S3. SECRET_KEY deve ser guardada fora do servidor.

- **Averitor Padrão** (2026-11-04): "local" virou "Averitor Padrão". Standalone = pasta do servidor; multi: a central escolhe (menu Backup) pasta ou integração da central (`platform_settings.default_backup`, `instancebackup.TenantStandard` → `backups.Service.Default`), com `offsite.Scoped` (subpasta Drive/prefixo S3 por tenant id) e `offsite.Fan` (grava em vários destinos lendo o arquivo uma vez; Padrão + própria). `destination.storage` é o efetivo (onde os arquivos vão). Trocar o Padrão não move backups antigos. Rota `PUT /api/v1/central/backup/default`.
- **Backup de apps publicados** (`specs/007-published-app-backup/`, só spec; sem plano/código): volumes persistentes + variáveis do Coolify, para apps com publicação gerenciada pelo Averitor; reaproveita destinos/agenda/retenção dos backups de apps. Decisão: **só Coolify no mesmo servidor** nesta versão (volumes remotos ficam para depois: agente ou SSH); variáveis cobertas nos dois casos. Clarificado: sem pausa no backup, restauração espelha variáveis, só administradores, backup ligado por padrão, limite de volumes (5 GB/app, global + exceções por tenant/app; acima dele o app não liga/reinicia/republica, sem derrubar o que roda; só o super admin/admin da instalação sobe o limite). Pastas no destino (mesma conexão): `workspaces/`, `apps/` (backup do Averitor na raiz); multi-tenant: pasta do slug do tenant na raiz com `apps/` e `workspaces/` dentro; mudança afeta backups de workspaces existentes (migrar/ler layout antigo, definir no plano). Plano pronto (plan/research/data-model/contracts/quickstart): helper efêmero lendo volumes do mesmo daemon Docker, arquivo `.avpub` cifrado, layout por `offsite.Scoped` aninhado + migração, `pubbackup.Gate` para o limite (o deploy nativo do Coolify por push não passa pelo Averitor: limitação aceita, a decidir). Inclui também monitoramento (armazenamento/memória/CPU) dos apps publicados na tela de Operações (US5, FR-028..031; `UsageSource`, mesmo coletor, só mesmo servidor). Tarefas geradas (`specs/007-published-app-backup/tasks.md`, T001–T053; ajustadas após /speckit-analyze: chave por tenant, agente antigo compatível, limite só nas ações do Averitor, layout local sem pasta de tenant, histórico `published_backup_runs`). Próximo: `/speckit-implement` (MVP = US1+US2).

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
- `internal/platform` `TestRenameKeepsAliasReservesSlugAndEndsSessions` falha desde antes dos backups externos (checado em HEAD limpo); não é regressão.
- `getByText('No backup externo')` no Playwright também acha a opção do select: use `.stat .label`.

## Integrações e documentação

Gitea/GitHub (origem), Coolify (publicação), OIDC (login), IA compatível com OpenAI, Docker via `docker-socket-proxy`, gateway opcional
([docs/integracoes.md](docs/integracoes.md)). Docs: `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`,
`docs/roteiro-multi-tenant.md`, `docs/historico-decisoes.md`, `deploy/README.md`, specs em `specs/`.
