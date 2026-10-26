# Implementation Plan: Hosts de Ambientes

**Branch**: `005-workspace-hosts` | **Date**: 2026-10-26 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/005-workspace-hosts/spec.md`

## Summary

Hoje todo ambiente de edição roda no Docker do servidor onde está o Averitor (`internal/runtime/docker`, que também mexe
direto em `/data`: pastas, arquivos de execução, backups, `du`). Esta funcionalidade separa **quem decide** (a central) de
**onde roda** (um *host de ambientes*), mantendo o servidor local como o host padrão. A abordagem, detalhada em
[research.md](research.md):

- **Agente de host** (`averitor agent`, mesmo binário e mesma imagem): processo pequeno nos hosts remotos que reusa o
  `docker.Client` atual, localmente, e expõe à central uma API HTTPS estreita (só as operações que o Averitor já usa).
  Substitui expor a API do Docker por TCP (que equivale a root no host) e resolve a rede: o agente é publicado por
  **HTTPS no domínio do host** (Coolify/proxy reverso do operador), o editor, o terminal e a prévia chegam por um
  *reverse proxy* do agente restrito a `averitor-ws-*`, e o proxy de IA responde dentro de cada rede de ambiente pelo
  próprio agente, que o encaminha ao **domínio HTTPS do proxy de IA da central** (R1, R2, R7).
- **Abstração `HostRuntime`** (`internal/wshosts`): a interface `workspaces.Runtime` passa a ser resolvida por host.
  Servidor local = `docker.Client` em processo (comportamento idêntico ao de hoje); remoto = cliente do agente. Os
  arquivos de execução (AGENTS.md, chaves) deixam de ser escritos pelo Averitor e viajam no pedido de start (R3).
- **Colocação por reserva** no `platform.db` (`workspace_hosts`, `host_placements`): escolha atômica de host em uma
  transação, com limite de segurança em % para memória e disco e desconto do que não é ambiente (Averitor, Coolify) (R4).
- **Saúde e reconciliação por host**: um job único e limitado (pool pequeno, prazo por host), 30 s de verificação e 3
  falhas para marcar indisponível (≤ 100 s); reconciliação a cada 5 min e ao voltar (R5).
- **Mover, esvaziar, perder** (R6) e **backups no host** com a mesma lista e retenção (R8).
- **Credenciais**: um token por host (e o endereço HTTPS do agente), cifrados no `platform.db` com o chaveiro existente;
  certificado válido do domínio, sem fixação (R2).

Instalações atuais atualizam sem ação: o servidor local existe sempre, os ambientes viram dele pela ausência de
colocação, e nenhuma tela nova aparece até o primeiro host remoto ser cadastrado.

## Technical Context

**Language/Version**: Go 1.26 (servidor, agente e cliente do agente); TypeScript 5, Lit 3, Material Web 2 (`web/`).

**Primary Dependencies**: nenhuma nova. `net/http` e `net/http/httputil` (agente e cliente, WebSocket por *hijack*), `moby/moby/client` (já usado),
`internal/secrets` (cifra das credenciais), `internal/platformdb` (SQLite). O `docker-socket-proxy` continua sendo o único
acesso ao Docker, agora também em cada host remoto.

**Storage**: `platform.db` (migração `0005_workspace_hosts.sql`): `workspace_hosts`, `host_placements`,
`host_tenant_rules`, `host_moves`. Banco dos tenants sem mudança. Pastas dos ambientes e backups ficam em `/data` de cada
host.

**Testing**: `go test` (alocação, máquina de estados, transação de reserva, cliente e agente via `httptest` TLS com Docker
falso), contrato do agente (`tests/contract`), integração (central + agente em processo com `docker` falso), vitest e
Playwright (tela de servidores com agente falso). A validação com dois servidores reais é manual (quickstart).

**Target Platform**: Linux amd64/arm64, Docker Engine; hosts com a mesma arquitetura das imagens.

**Project Type**: serviço web (Go) com front-end Lit embutido, mais o subcomando `agent`.

**Performance Goals**: indisponível em ≤ 2 min (SC do spec); escolha de host < 50 ms; verificação e reconciliação
proporcionais ao número de hosts; *reverse proxy* do editor com sobrecarga < 20 ms por conexão adicional ao trajeto de rede.

**Constraints**: nenhuma porta publicada, nenhuma VPN exigida (só HTTPS); plano de controle < 512 MB com 10 hosts cadastrados e sem ambientes ligados; agente < 50 MB residentes;
nenhuma ação obrigatória na atualização; nenhum dado do ambiente guardado na central.

**Scale/Scope**: meta medida de 10 hosts, sem limite imposto; 20 ambientes ligados por host (porte de referência atual).

## Constitution Check

*GATE: passa antes da pesquisa; reavaliado após o desenho.*

| Princípio | Avaliação |
|-----------|-----------|
| I. Leveza | O plano de controle ganha um job e um cliente TLS por host (~poucos MB; medir com 10 hosts falsos). O agente é um processo residente novo, **só nos hosts remotos**, justificado em Complexity Tracking. Nada novo roda no servidor local. **Passa**, com medição obrigatória (T de desempenho). |
| II. Simplicidade | Pessoas e admins de tenant não veem hosts (FR-010). O super admin cadastra um host com um comando copiável e um teste de conexão. **Passa.** |
| III. Provisionamento idempotente | Colocação, reconciliação e start continuam idempotentes; mover é retomável e nunca altera a origem. **Passa.** |
| IV. Desacoplamento por contrato | Contrato `HostRuntime` com duas implementações (local, agente); apps publicados não são afetados. **Passa.** |
| V. Segurança | HTTPS com certificado válido + token por host, cifrado em repouso; endpoint público do proxy de IA só com credencial por ambiente e limitação de falhas; API do agente restrita a nomes/ids validados, sem passagem direta ao Docker; isolamento entre tenants igual ao local (redes por app). Credenciais fora de logs/auditoria. **Passa.** |
| VI. Trabalho nunca se perde | Host indisponível nunca recria nem apaga; mover só apaga a origem após confirmação; perdido recria do Git. **Passa.** |
| VII. Self-hosted / multi-tenant | Vale nos dois modos; limites por tenant somam todos os hosts (FR-024). **Passa.** |
| Restrições técnicas | Só tráfego web (HTTPS); sem UDP, VPN, SSH nem portas publicadas. **Passa.** |

**Reavaliação pós-desenho**: sem mudança. O ponto de atenção é o proxy de IA remoto (R7): passa a existir um **domínio HTTPS público do proxy de IA**
(só aceita credenciais de ambiente; falhas de autenticação limitadas por origem) e o domínio do agente em cada host;
ambos documentados e testados no quickstart.

## Project Structure

### Documentation (this feature)

```text
specs/005-workspace-hosts/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── agent-api.md        # API central → agente
│   └── platform-api.md     # rotas da operação global / central
└── tasks.md                # /speckit-tasks
```

### Source Code (repository root)

```text
cmd/averitor/
├── agent.go                       # subcomando `averitor agent` (servidor do agente)
├── hosts_wiring.go                # monta o registro de hosts, jobs de saúde/reconciliação
internal/
├── wshosts/                       # NOVO: registro, colocação, saúde, mover, regras por tenant
│   ├── store.go  placement.go  health.go  reconcile.go  move.go  rules.go  runtime.go
├── agent/                         # NOVO: servidor do agente (usa docker.Client local) e reverse proxy do editor
│   ├── server.go  webproxy.go  aiforward.go  files.go
├── agentclient/                   # NOVO: cliente HTTPS + token (HTTP e WebSocket); implementa HostRuntime
├── runtime/docker/                # StartSpec passa a levar Files; métodos de backup/lista/estatística expostos ao agente
├── workspaces/                    # Runtime resolvido por host; PrepareMounts vira montagem de Files
├── backups/  scheduler/  metrics/  imageupdate/  proxy/  tenantlife/   # resolvem o host do app
├── platformdb/migrations/0005_workspace_hosts.sql
└── api/hosts_handlers.go          # /platform/hosts, mover, regras por tenant
web/src/pages/                     # "Servidores" na operação global e ação "mover" no ambiente
tests/{contract,integration,e2e}/
deploy/                            # compose do agente, guia de preparo de host
```

**Structure Decision**: um pacote novo de domínio (`wshosts`), um de servidor (`agent`) e um de cliente (`agentclient`),
sem novo serviço no servidor local; o restante são mudanças pontuais para resolver o host do app.

## Complexity Tracking

| Violação | Por que é necessária | Alternativa mais simples rejeitada porque |
|----------|---------------------|--------------------------------------------|
| Processo residente novo (`averitor agent`) nos hosts remotos | Dá à central só as operações que ela já usa (FR-003), alcança os contêineres por uma porta HTTPS única e atende o proxy de IA dentro das redes dos ambientes; reusa o código do `docker.Client` sem reescrita | Expor a API do Docker por TCP+TLS: dá root no host (viola FR-003), não resolve acesso de rede aos contêineres (ficam em redes bridge locais), e exigiria reescrever tudo que hoje usa `os.*` em `/data` via contêineres auxiliares |
| Cliente HTTP/WebSocket próprio (`agentclient`) | O editor e o terminal precisam de *upgrade* e de streaming pelo agente | Usar só chamadas de requisição/resposta: não serve a WebSocket do editor nem ao terminal |
