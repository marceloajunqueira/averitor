# Implementation Plan: Plataforma de Governança de Workspaces (Averitor)

**Branch**: `001-workspace-governance-platform` | **Date**: 2026-09-29 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/001-workspace-governance-platform/spec.md`

## Summary

O Averitor é uma plataforma leve, self-hosted e preparada para multi-tenant, na qual o admin cria apps a partir de
Receitas e colaboradores leigos (user) os abrem em um ambiente de edição com IA. A criação do repositório, do ambiente e da
publicação são etapas nativas e idempotentes de um motor de provisionamento (não scripts por template). A abordagem técnica,
detalhada em [research.md](research.md), é um binário Go único com SQLite e frontend Material Design 3 escuro embutido, que:

- provisiona repositórios (Gitea, GitHub) e publicações (Coolify) por adaptadores com contrato comum;
- executa um contêiner por workspace, criado a partir de uma imagem pré-construída (code-server + Zoo Code), com rede e diretório
  persistente próprios por app, que nasce desligado e volta exatamente como estava;
- faz proxy por caminho do editor e do terminal, com bloqueio de uso, carência, limite de inatividade da janela e TTL;
- mantém a publicação desacoplada: o Averitor só cria e prepara o app no Coolify, que o gerencia depois.

## Technical Context

**Language/Version**: Go 1.23+ (backend, binário estático); TypeScript 5 (frontend)

**Primary Dependencies**: Docker Engine client (`github.com/moby/moby/client`), `coreos/go-oidc`, `golang.org/x/oauth2`,
`modernc.org/sqlite`, roteador `net/http` (stdlib), biblioteca de regras do gitleaks (varredura); frontend: Lit,
`@material/web`, xterm.js, Vite (só em build)

**Storage**: SQLite (WAL) em `/data/averitor.db`; diretórios por app em `/data/workspaces/{appId}` para os dados dos ambientes
(tudo sob `/data`, em um único local para backup)

**Testing**: `go test` (unidade e contrato dos adaptadores com `httptest`), testes de integração do motor de provisionamento,
Playwright + axe-core (fluxos e WCAG AA), teste de orçamento de memória (200 usuários, 500 apps)

**Target Platform**: Linux (amd64 e arm64), contêiner Docker; atrás de túnel/proxy reverso somente TCP

**Project Type**: web-service (backend Go + SPA embutida) mais a imagem do workspace

**Performance Goals**: retomar um ambiente em até 60 s; desligar em até 2 min após o fim do TTL; liberar acesso revogado em
até 5 min; criação de app em até 5 min (SC-001, SC-006, SC-009)

**Constraints**: plano de controle com menos de 512 MB de memória (SC-005); sem serviço residente adicional (nem banco
externo); só tráfego web TCP (FR-033); nenhum segredo na interface ou nos logs; todo texto de interface por catálogo i18n

**Scale/Scope**: até 200 usuários, 500 apps e 20 ambientes ligados ao mesmo tempo, uma empresa (v1); cerca de 12 telas
(admin: apps, criar app, Receitas, áreas e usuários, conexões, marca, configurações, alertas, operação, auditoria; user:
lista de ambientes)

## Constitution Check

*GATE: passou antes da Fase 0 e foi reavaliado após a Fase 1.*

| Princípio | Verificação | Resultado |
|---|---|---|
| I. Leveza | Go + SQLite, sem Postgres e sem agentes por contêiner; orçamento medido em teste; ambientes nascem desligados e TTL desliga os ociosos | Passa |
| II. Simplicidade para não técnicos | Tela do user só lista/abre; textos via i18n pt-BR; Material Design escuro; WCAG 2.1 AA verificada com axe-core; seleção por lista | Passa |
| III. Provisionamento nativo | Motor de etapas idempotentes e retomáveis; nada em scripts por Receita; valores de ambiente vêm da configuração | Passa |
| IV. Desacoplamento | Contratos `RepoProvider`, `Publisher`, `IdentityProvider`; editor trocável pela Receita; apps publicados independentes | Passa |
| V. Segurança e governança | OIDC e domínios autorizados; segredos criptografados; AGENTS.md por montagem `:ro`; auditoria; política de aprovação da IA com padrão seguro; rede Docker própria por ambiente ligado (nenhum outro contêiner alcança o editor) | Passa, com risco tratado (ver Complexity Tracking) |
| VI. Trabalho nunca se perde | Diretório por app sob `/data` com tudo; imagem pré-construída; retomada sem reinstalar; local único e documentado | Passa |
| VII. Self-hosted e multi-tenant | Uma imagem e um diretório `/data`; `org_id` em tudo; marca por organização | Passa |

**Reavaliação pós-design**: o modelo de dados ([data-model.md](data-model.md)) e os contratos ([contracts/](contracts/))
mantêm todos os princípios; nenhuma violação nova.

## Project Structure

### Documentation (this feature)

```text
specs/001-workspace-governance-platform/
├── plan.md              # Este arquivo (/speckit-plan)
├── research.md          # Fase 0 (/speckit-plan)
├── data-model.md        # Fase 1 (/speckit-plan)
├── quickstart.md        # Fase 1 (/speckit-plan)
├── contracts/           # Fase 1 (/speckit-plan)
│   ├── rest-api.md
│   ├── provider-adapters.md
│   └── workspace-runtime.md
├── checklists/
│   └── requirements.md
└── tasks.md             # Fase 2 (/speckit-tasks; NÃO criado aqui)
```

### Source Code (repository root)

```text
cmd/
└── averitor/
    └── main.go                    # composição, configuração por variáveis, servidor HTTP

internal/
├── config/                        # leitura e validação da configuração de instalação
├── db/                            # SQLite, migrações embutidas, fila de escrita
├── orgctx/                        # organização da requisição (uma organização na v1)
├── auth/                          # OIDC, sessões, domínios autorizados, perfis admin/user
├── users/                         # usuários e primeiro login
├── areas/                         # áreas, membros e espelhamento por provedor
├── recipes/                       # Receitas versionadas, disponibilização por área e Receita padrão (`default/`)
├── connections/                   # conexões de repositório, publicação e identidade, com teste de conexão
├── settings/                      # configurações da organização (modelo de IA, TTL, limites, domínios, retenções)
├── apps/                          # apps, pastas, estados e exclusão
├── workspaces/                    # ciclo de vida, bloqueio, carência, TTL, capacidade
├── provisioning/                  # motor de etapas idempotentes e retomáveis
├── providers/
│   ├── repo/
│   │   ├── gitea/
│   │   └── github/
│   └── publisher/
│       └── coolify/
├── runtime/
│   └── docker/                    # contêineres, redes, exec, montagens somente leitura
├── proxy/                         # proxy por caminho do editor e sessões de janela
├── terminal/                      # docker exec por WebSocket
├── scheduler/                     # tick único: TTL, carência, inatividade, métricas, retenção
├── metrics/                       # amostragem e consulta do painel de operação
├── alerts/                        # painel de alertas do admin
├── audit/                         # trilha de auditoria e retenção
├── scan/                          # detecção de segredos
├── secrets/                       # criptografia em repouso (AES-256-GCM)
├── branding/                      # marca por organização
├── i18n/                          # catálogos e chaves de mensagens de erro da API
└── api/                           # handlers REST e serialização

web/                               # SPA (Lit + @material/web), i18n, tema escuro, build Vite
├── src/
│   ├── components/
│   ├── pages/
│   ├── i18n/
│   └── theme/
└── tests/

workspace-image/                   # imagem pré-construída do workspace
├── Dockerfile
├── entrypoint.sh                  # só renderiza configuração e inicia o code-server
└── git-identity-wrapper.sh

deploy/
├── Dockerfile                     # imagem mínima do Averitor
└── compose.coolify.yaml           # inclui docker-socket-proxy e diretório /data

tests/
├── contract/                      # adaptadores contra servidores HTTP falsos
├── integration/                   # provisionamento, bloqueio, TTL, persistência
├── e2e/                           # Playwright + axe
└── memory/                        # semeia 200 usuários e 500 apps e mede o RSS
```

**Structure Decision**: aplicação web de um único repositório: backend Go (`cmd/`, `internal/`), frontend SPA (`web/`) embutido
no binário, mais a imagem do workspace (`workspace-image/`) e artefatos de implantação (`deploy/`). Não há biblioteca
separada nem segundo serviço, para preservar a leveza (Princípio I).

## Complexity Tracking

| Violação / risco | Por que é necessário | Alternativa mais simples rejeitada porque |
|---|---|---|
| Acesso ao socket do Docker (equivale a root no host) | Criar, iniciar, parar contêineres/redes e abrir `exec` para o terminal | Kubernetes ou um agente externo aumentam memória e operação; mitigado com `docker-socket-proxy` restrito, contêineres sem privilégio e sem `sudo` |
| Toolchain de frontend (Node/Vite) | Componentes Material Design oficiais, acessíveis e traduzíveis | HTML puro com CSS manual não entrega Material Design nem WCAG AA com custo razoável; a toolchain só existe em build, não em execução |
| Segundo caminho de webhook (Averitor recebe `push`) | Varredura de segredos por evento e resultado da publicação | Só varredura diária deixaria o prazo de 24 h no limite e sem status de publicação imediato |
| Imagem própria do workspace | Evitar reinstalação a cada start (Princípio VI) | Instalar no start repete os problemas do sistema anterior (lento, fora do volume) |
| Dependência `github.com/moby/moby/client` (cliente Docker; sucessor do módulo `docker/docker`) | Criar redes/contêineres, `exec` e estatísticas; é a integração central do runtime | Chamar o socket à mão duplicaria o protocolo. Estimativa: até 15 MB de heap; medir na T127 |
| Dependência `modernc.org/sqlite` | Banco embutido sem CGO e sem serviço residente | Postgres residente custaria centenas de MB. Estimativa: cache de 16 MB configurado; medir na T127 |
| Dependências `coreos/go-oidc` e `golang.org/x/oauth2` | Login OIDC seguro sem escrever protocolo criptográfico próprio | Implementação manual seria insegura. Estimativa: menos de 5 MB |
| Dependência `gorilla/websocket` | Proxy de WebSocket do editor e do terminal | `net/http` sozinho não entrega WebSocket. Estimativa: menos de 2 MB |
| Biblioteca de regras `gitleaks/v8` | Detecção de segredos (US9) | Escrever regras próprias seria frágil. Roda em subcomando de vida curta (`averitor scan`) com teto de memória, fora do processo principal, e o impacto é medido na T127 com a varredura ativa |
