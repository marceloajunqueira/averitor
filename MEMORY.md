# MEMORY.md — Averitor

Memória persistente do projeto. Leia primeiro ao abrir uma sessão; atualize a cada mudança relevante.

> **Manutenção (obrigatória):** este arquivo é lido a cada sessão e consome tokens. Mantenha-o abaixo de ~6 KB; ao passar
> disso, condense o histórico (o antigo está em [docs/historico-decisoes.md](docs/historico-decisoes.md)), apague o que já está
> no código/docs/Git e preserve decisões de negócio, variáveis, pendências e armadilhas.

## O que o app faz

Plataforma de governança de workspaces, vendida como SaaS: o admin cria **Receitas**; cada **área** da empresa ganha apps com
repositório (Gitea/GitHub), ambiente de edição com IA no navegador (contêiner Docker por app) e publicação (Coolify, gateway opcional).
O código é da empresa. Detalhes: [docs/requisitos.md](docs/requisitos.md), specs em `specs/001..005`.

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

## Spec 004 — Multi-tenant (detalhes em [docs/historico-decisoes.md](docs/historico-decisoes.md))

Publicado e rodando na instância de teste: bancos por tenant + `platform.db`, central e portais por Host, proxy de IA (`AI_PROXY=1`), sessão
de suporte, conversão standalone → multi-tenant (encerra as sessões). Compose: `AVERITOR_MODE`/`TENANT_DOMAIN` com padrão `auto`.
**Falta:** limites/planos por tenant, fila justa, cota de IA da plataforma, assistente de conversão na web, medição com 50 tenants, revisão
de segurança (tarefas T0xx em `specs/004-.../tasks.md`). Roteiro real: [docs/roteiro-multi-tenant.md](docs/roteiro-multi-tenant.md).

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

## Contexto de negócio (IA)

DeepSeek-V4.1-Flash no Azure Foundry (sem visão) + Fireworks (2M TPM global, ~300k por chave de área). Decidido: **sem** controle de
TPM no proxy (só medir). O preço de leitura de cache da chave vale mesmo sem a marcação de cache (o Foundry recusa a marcação).

## Variáveis de ambiente (só nomes; descrição em [deploy/README.md](deploy/README.md))

Obrigatórias: `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, e `BOOTSTRAP_TOKEN` (sem OIDC). Multi-tenant: `AVERITOR_MODE`,
`TENANT_DOMAIN`, `SUPER_ADMIN_EMAILS`, `TENANT_DB_OPEN`, `PORTAL_UPSTREAM`. Opcionais: `AI_PROXY`, `AI_PROXY_ADDR`, `OIDC_*`,
`*_CONCURRENCY`, `DATA_DIR`, `DATA_HOST_PATH`, `DOCKER_HOST`, `WORKSPACE_IMAGE[_OPENCODE]`, `ENABLE_AGENTS`, `WORKSPACE_UID`,
`SERVER_PROTECT_PERCENT`, `AI_PROXY_PUBLIC_URL`, `HOSTS_HEALTH_INTERVAL|FAIL_THRESHOLD|RECONCILE_INTERVAL|WORKERS`; agente: `AGENT_TOKEN`, `AI_UPSTREAM`, `AGENT_LISTEN`, `AI_FORWARD_ADDR`. Gateway: `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`,
`GATEWAY_CONTROL_URL`, `GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`, `GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR`.
Testes remotos (`tests/remote`): `AVERITOR_TEST_URL`, `AVERITOR_TEST_SESSION_COOKIE`, `AVERITOR_TEST_MUTATE`, `AVERITOR_TEST_APP_ID`
(a pessoa preenche em **Variáveis**; ao terminar, ela deve sair da sessão e apagar o cookie).

## Armadilhas

- `ctx` sem tenant falha no banco roteado de propósito: todo trabalho em segundo plano precisa de `orgctx.With(ctx, tenantID)`.
- O portal devolve o SPA para qualquer GET desconhecido: testes checam o conteúdo, não o status.
- Mudança nas Receitas/AGENTS.md vale na próxima vez que o ambiente liga; só ambientes ligados depois usam o proxy de IA.
- Não criar arquivo e rodar comando dependente na mesma leva paralela; não usar `pkill`.
- Ambientes do portal dividem a origem (`/w/{slug}/`): todo armazenamento do navegador dos agentes de conversa passa pelo prefixo
  `averitor:<appId>:` do `chatshim.js` (corrigido o vazamento de conversa do OpenCode entre ambientes em 2026-10-27).

## Integrações e documentação

Gitea/GitHub (origem), Coolify (publicação), OIDC (login), IA compatível com OpenAI, Docker via `docker-socket-proxy`, gateway opcional
([docs/integracoes.md](docs/integracoes.md)). Docs: `README.md`, `docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`,
`docs/roteiro-multi-tenant.md`, `docs/historico-decisoes.md`, `deploy/README.md`, specs em `specs/`.
