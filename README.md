# Averitor

Plataforma de governança de workspaces: o admin define **Receitas**; cada **área** cria apps a partir delas, edita com
IA no navegador (um contêiner Docker por app) e publica via Coolify, com o código no Gitea ou GitHub. Também faz o **backup cifrado dos apps publicados** (dados persistentes e variáveis, com Coolify no mesmo servidor), aplica um limite de tamanho aos dados desses apps e mostra o consumo deles na tela Operação (spec 007; veja [docs/manual-de-uso.md](docs/manual-de-uso.md)).

## Executar

- Produção: veja [deploy/README.md](deploy/README.md) (`deploy/compose.coolify.yaml`).
- Multi-tenant (central de super admins e um subdomínio por tenant): [deploy/README.md](deploy/README.md) ("Instalar em multi-tenant") e o roteiro de teste [docs/roteiro-multi-tenant.md](docs/roteiro-multi-tenant.md).
- Vários servidores de ambientes (agente `averitor agent`, `deploy/compose.agent.yaml`): [deploy/README.md](deploy/README.md) ("Hosts de ambientes").
- Teste local: `./run.sh` (sobe o Averitor com um login de teste, `cmd/devidp`; porta 8081). Exige Docker.
- Build: `make build` (frontend + binário em `bin/averitor`); imagens: `make image`.

## Testar

- `make test` (Go: `./cmd/... ./internal/... ./tests/...`; use `TEST_DOCKER=1` para os testes com Docker)
- `make lint` (go vet + lint do frontend); `make fmt`; frontend: `cd web && npm test`
- `make test-e2e`: Playwright (`tests/e2e`, com a API simulada; instala o Chromium). O isolamento do OpenCode entre ambientes
  (`chat_isolation.spec.ts`) roda também com o OpenCode de verdade se `OPENCODE_BIN` apontar para o binário da versão do `Dockerfile.opencode`.
- `make test-remote`: testes contra uma instância instalada (a VPS de testes), veja [tests/remote/README.md](tests/remote/README.md)
- Orçamento de memória e servidor real (incluindo o multi-tenant e a conversão de uma instalação antiga): `tests/memory` (inclui o backup de 5 GB de um app publicado em fluxo e 50 apps monitorados; o de 5 GB leva cerca de 30 s e é pulado com `-short`)
- CI: [.github/workflows/tests.yml](.github/workflows/tests.yml) roda frontend, Go, Go com Docker e e2e a cada push e pull request.
- Lista de entrega: [docs/release-checklist.md](docs/release-checklist.md)

## Variáveis de ambiente

`PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`, `BOOTSTRAP_TOKEN`, `OIDC_ISSUER`, `OIDC_CLIENT_ID`,
`OIDC_CLIENT_SECRET`, `PROVISION_CONCURRENCY`, `START_CONCURRENCY`, `STOP_CONCURRENCY`, `DATA_DIR`, `DATA_HOST_PATH`,
`DOCKER_HOST`, `WORKSPACE_IMAGE`, `WORKSPACE_IMAGE_OPENCODE`, `ENABLE_AGENTS`, `PUBLISHED_BACKUP_CONCURRENCY`, `WORKSPACE_UID`, `AI_PROXY`, as do multi-tenant (`AVERITOR_MODE`, `TENANT_DOMAIN`, `SUPER_ADMIN_EMAILS`, `TENANT_DB_OPEN`, `PORTAL_UPSTREAM`) e as do gateway
(`GATEWAY_*`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`), hosts de ambientes (`AI_PROXY_PUBLIC_URL`, `HOSTS_*`; no agente `AGENT_TOKEN`, `AGENT_ALLOW_CIDR` e `AGENT_TRUSTED_PROXIES` (opcionais), `AI_UPSTREAM`, `AGENT_LISTEN`, `AI_FORWARD_ADDR`). Significado de cada uma em [deploy/README.md](deploy/README.md).

## Estrutura

| Pasta | Conteúdo |
|---|---|
| `cmd/averitor`, `cmd/devidp` | Binário principal e login de teste |
| `internal/` | Domínios: `apps`, `workspaces`, `recipes`, `publications`, `providers`, `runtime/docker`, `auth`, `scheduler`, `jobs`, `gateway` etc. |
| `web/` | Frontend (embutido no binário) |
| `workspace-image/` | Imagem e entrypoints do ambiente de edição |
| `deploy/` | Dockerfile e composes de instalação |
| `specs/` | Especificações 001 (plataforma), 002 (gestão da publicação), 003 (agentes), 004 (multi-tenant e central), 005 (hosts de ambientes), 006 (servidor por tenant, cota e Operação da central) |
| `tests/` | `contract`, `integration`, `e2e`, `memory`, `remote` (contra uma instância instalada) |
| `docs/` | Requisitos, manual de uso, integrações e guias técnicos |

Veja também [MEMORY.md](MEMORY.md) (estado do projeto e decisões).
