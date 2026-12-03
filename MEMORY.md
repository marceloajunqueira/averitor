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
  `export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath`; sem `-race`; `tests/integration` pede
  `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`. Web: `cd web && npx tsc --noEmit && npx vitest run &&
  node scripts/i18n-lint.mjs`; e2e: `cd tests/e2e && npx playwright test`.

## Fluxo com a pessoa

- Regra fixa: **tudo novo é aditivo e seguro para standalone e para multi-tenant sem servidores remotos.** "Publicar alterações" empurra `HEAD`
  para `origin/main`; eu nunca faço `git push`, só commits locais (com o trailer Co-authored-by). Tag `v2026.10.21` = última versão pré-multi-tenant.
- Produção: a central (`averitor.marcelojunqueira.com.br`, multi-tenant) hospeda **growth, benati e dev**; este ambiente roda **dentro da central**. Detalhes em `docs/historico-decisoes.md`.

## Specs

- **004 multi-tenant** (publicado): bancos por tenant + `platform.db`, central e portais por Host. Falta: planos por tenant, fila justa, cota de IA, medição com 50 tenants, revisão de segurança.
- **005 hosts de ambientes** (implementada): agente `averitor agent` por HTTPS. **Pendências:** gate T004 (Traefik do Coolify repassa WebSocket ao agente?) e T083 (2 VPS). **Não colocar ambientes reais em servidor remoto antes.** O teste de conexão baixa a imagem do ambiente em segundo plano se o host não a tem (`Service.pullImage`; a tela mostra "baixando…" e repete o teste; antes reprovava e o host nunca ativava). Arquitetura do host diferente da central (ex.: amd64 × arm64) é só **aviso** no teste de conexão; mover app/tenant com dados entre arquiteturas é recusado (`archMismatch`, motivo `arch_mismatch`). Armadilha: o HEALTHCHECK da imagem (8080/healthz) deixava o agente *unhealthy* e o Traefik não roteava; `compose.agent.yaml` agora tem healthcheck próprio e o agente escuta na **8080** (só `expose: 8080`: a imagem já tem `EXPOSE 8080` e o Traefik usa a menor porta exposta; com 8091 junto escolhia a 8080 → 502) (**[validar]** no Coolify real).
- **006 servidor por tenant, cota e Operação da central** (implementada, fakes): `tenants.host_id`, mover tenant (dados e backups), `internal/tenantlimits`. **T095 (servidores reais) pendente.**
- **Backups** (`internal/backups`, `offsite`, `instancebackup`; detalhe em `docs/historico-decisoes.md`; **só validado com fakes** de Drive/S3/agente). Pendência: Drive/S3 reais e agente real.
- **007 backup de apps publicados** (implementada, T001–T052; `specs/007-published-app-backup/`; **só validada com fakes** de Coolify/Docker/Drive/S3/agente): `internal/pubbackup` (`.avpub` cifrado, chave **por tenant**; volumes + variáveis do Coolify só no **mesmo servidor**), limite de volumes 5 GB/app (`Gate` bloqueia ligar/reiniciar/republicar **pelo Averitor**; push direto do Coolify **não**), `publishedApps` na Operação, layout `workspaces/`/`apps/`/raiz (migração por destino), S3 multipart > 2 GiB. Protocolo do agente **não mudou**. **Pendente T053 (servidor real):** rótulos do Coolify (Dockerfile/compose), deriva das variáveis, Drive/S3 + migração, agente da 005, latência do app no backup (≤ +20%), push com app acima do limite.
- **UI (2026-11-11):** filtros da lista de Apps na `sessionStorage`; balão de memória/disco na barra do editor (`GET /my/apps/{id}/usage`); Operação com ligados/desligados e ordem padrão por memória. Detalhes em `docs/historico-decisoes.md`.

## Contexto de negócio (IA)

DeepSeek-V4.1-Flash no Azure Foundry (sem visão) + Fireworks (2M TPM global, ~300k por chave de área). Decidido: **sem** controle de TPM no proxy
(só medir). O preço de leitura de cache da chave vale mesmo sem a marcação de cache.

## Variáveis de ambiente (só nomes; descrição em [deploy/README.md](deploy/README.md))

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC). Multi-tenant: `AVERITOR_MODE`, `TENANT_DOMAIN`,
`SUPER_ADMIN_EMAILS`, `TENANT_DB_OPEN`, `PORTAL_UPSTREAM`. Opcionais: `AI_PROXY`, `AI_PROXY_ADDR`, `OIDC_*`, `*_CONCURRENCY`, `DATA_DIR`,
`DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE[_OPENCODE]`, `ENABLE_AGENTS`, `WORKSPACE_UID`, `PUBLISHED_BACKUP_CONCURRENCY`, `SERVER_PROTECT_PERCENT`, `AI_PROXY_PUBLIC_URL`,
`HOSTS_HEALTH_INTERVAL|FAIL_THRESHOLD|RECONCILE_INTERVAL|WORKERS`; agente: `AGENT_TOKEN`, `AGENT_ALLOW_CIDR`, `AGENT_TRUSTED_PROXIES`, `AI_UPSTREAM`, `AGENT_LISTEN`,
`AI_FORWARD_ADDR`. Gateway (`GATEWAY_*`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`) e testes remotos (`AVERITOR_TEST_*`, a pessoa preenche em **Variáveis**): ver `deploy/README.md` e `tests/remote/README.md`.

## Armadilhas

- `ctx` sem tenant falha no banco roteado de propósito: todo trabalho em segundo plano precisa de `orgctx.With(ctx, tenantID)`.
- O portal devolve o SPA para qualquer GET desconhecido: testes checam o conteúdo, não o status.
- Mudança nas Receitas/AGENTS.md vale na próxima vez que o ambiente liga; só ambientes ligados depois usam o proxy de IA.
- Coolify: o compose **não** leva etiquetas do Traefik para tenants; Domains separados por vírgula **sem espaço**; nuvem laranja do Cloudflare quebra o ACME.
- `internal/platform` `TestRenameKeepsAliasReservesSlugAndEndsSessions` falha desde antes dos backups externos (checado em HEAD limpo); não é regressão. `internal/api` `TestAIUsageReportFiltersAndValidatesTheQuery` falha na virada do dia (data); não é da feature 007.
- Retenção de backups (2026-11-18): a poda não pode depender do backup do dia nem da lista do externo (antes, falha de criação/envio ou de listagem pulava a poda e os antigos acumulavam); erro ao apagar um arquivo não interrompe os demais. Vale para `backups`, `pubbackup` e `instancebackup`. Causa real em produção **[validar]** nos logs ("backup diário falhou").
- Drive legado (2026-12-02): havia arquivos antigos no formato raiz `appID--arquivo` (sem `appProperties`), e a listagem/apagamento do Drive só enxergava o formato novo por pasta com metadados; isso bloqueava a retenção externa e acumulava backups além do prazo. `internal/offsite/gdrive.go` agora lista/abre/apaga também o formato legado para a poda funcionar.
- Backups: `backupExcludes` (cache fora do tar) já foi revertido por um salvamento automático; confira em `internal/runtime/docker/backup.go`. Rótulos Coolify (`coolify.managed`, UUID no nome) ainda **[validar]**. Fakes de teste do `pubbackup` estão em `internal/pubbackup/fakes_test.go` e `internal/api/published_backup_handlers_test.go`.

## Integrações e documentação

Gitea/GitHub (origem), Coolify (publicação), OIDC (login), IA compatível com OpenAI, Docker via `docker-socket-proxy`, gateway opcional
([docs/integracoes.md](docs/integracoes.md)). Docs: `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`,
`docs/roteiro-multi-tenant.md`, `docs/historico-decisoes.md`, `deploy/README.md`, specs em `specs/`.

- 2026-12-03: log "saúde do Averitor" agora a cada 30 min (avisos de lentidão/travamento continuam imediatos). Jobs de backup (`backup-diario`, `backup-apps-publicados`, `backup-averitor`) alinhados à hora cheia UTC (`Scheduler.Align`). `BackupHour` é UTC (03 = 00h BRT). Poda no Drive ainda sem causa confirmada: aguardar logs "retenção do backup…".
- 2026-12-03: botão "Aplicar retenção agora" (Config → Backups: ambientes, apps publicados; central: Averitor). Salva a config, confirma e poda em segundo plano sem criar backup (`POST /api/v1/backups/retention`, `/published-backups/retention`, `/instance-backups/retention`, `/central/backup/retention`; `StartRetention` nos 3 serviços, `runOrgMode(pruneOnly)`).
- 2026-12-03: `Drive.Delete` agora varre todas as pastas do app (podia haver duplicadas) e acha cópias sem appProperties pelo nome (a poda logava "vencidos 25, falhas 0" mas não apagava). Salvar config com storage local ignora `backupConnectionId` antigo (erro settings.invalid).
- 2026-12-03: em prod o DELETE do Drive devolvia 404 em arquivos listados (conta sem permissão de apagar) e era tratado como sucesso. `deleteFile` agora confere o arquivo (GET com capabilities, loga), tenta lixeira (PATCH trashed) e só dá erro se nem isso for possível. Lixeira ainda ocupa espaço até ser esvaziada.
- 2026-12-03: causa real da poda sem efeito: Drive compartilhado + conta sem papel Gerenciador (canDelete=false, canTrash=true) → DELETE dá 404. Agora vai direto à lixeira (`trashOnly`); espaço só volta ao esvaziar a lixeira (ou dar papel Gerenciador). Ver docs/integracoes.md.
- 2026-12-03: confirmado em prod: a poda funcionou (90→15 backups). Logs de depuração do Delete removidos; ficam os INFO de retenção e um WARN único quando a conta só pode mandar à lixeira.
