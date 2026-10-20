# Implementation Plan: Multi-Tenant com Central de Administração

**Branch**: `004-multi-tenant-central` | **Date**: 2026-10-19 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/004-multi-tenant-central/spec.md`

## Summary

O Averitor passa a funcionar em **dois modos** escolhidos na instalação: **standalone** (um tenant no domínio principal, o
modo das instalações atuais e dos servidores dedicados) e **multi-tenant** (vários tenants, cada um num subdomínio, com uma
**central** de super admins acima deles). Os dois modos usam o mesmo código e a mesma estrutura de dados. A abordagem,
detalhada em [research.md](research.md), tem oito partes:

- **Banco por tenant roteado pelo contexto** (`internal/db`, `internal/platformdb`): `db.DB.Read/Write` viram uma interface
  com os 6 métodos que os 36 arquivos já usam e escolhem o arquivo `tenants/<id>/tenant.db` pelo tenant do `ctx`; sem tenant,
  falham. Os dados da plataforma ficam em `platform.db`. Nenhum repositório precisa ser reescrito (R1).
- **Resolução por host e gateway** (`internal/platform`, `internal/gateway`): o tenant vem do `Host`; o gateway segue como
  ingresso, com os hosts de portal e o estado de cada tenant no snapshot, e mostra a página neutra de host desconhecido (R2).
- **Segredos por tenant** (`internal/secrets`): chave por tenant derivada da chave mestra (HKDF) com compatibilidade para o
  que já está gravado e reselagem em segundo plano (R3).
- **Central e perfis** (`internal/platform`): super admins fixos por variável de ambiente mais cadastrados, login próprio da
  central, sessão de suporte auditada, convite de primeiro acesso do admin do tenant (R4, R13).
- **Limites, admissão e proteção** (`internal/tenantlimits`): planos, limites globais por tenant, reservas contra corrida,
  proteção do servidor em 90% e limite rígido de 98% do ambiente com desligamento ordenado (R5).
- **Fila global justa e operação global** (`internal/jobs`, `internal/api`): rodízio por tenant na fila existente; tela
  única de ambientes, servidor e fila na central; o card do servidor e o de filas saem da operação do tenant (R6, R7).
- **Proxy de IA geral** (`internal/aiproxy`): dentro do processo, em listener próprio alcançável só pelas redes dos
  ambientes; a chave real nunca entra no ambiente; medição por app e pessoa, relatórios, cota do plano e tetos (R8, R9).
- **Ciclo de vida e portabilidade** (`internal/platform`, `internal/tenantexport`): suspensão (inclusive apps publicados),
  renomeação com alias, remoção com retenção, backup, exportação e importação por tenant, conversão standalone →
  multi-tenant, **importação de instalações standalone existentes como tenants** (para juntar várias numa só, com a chave
  antiga e a cópia das pastas de trabalho) e tarefas periódicas por tenant com isolamento de falha (R10 a R12, R16).

A atualização de uma instalação atual vira standalone **sem nenhuma ação manual**: o banco único é copiado com segurança
para o primeiro tenant, os endereços, o login e as sessões não mudam.

## Technical Context

**Language/Version**: Go 1.26 (`go.mod`) no servidor, gateway e proxy; TypeScript 5 com Lit 3 e Material Web 2 no front-end
(`web/`).

**Primary Dependencies**: as existentes (`modernc.org/sqlite`, `coreos/go-oidc`, `moby` client, `gorilla/websocket`,
`golang.org/x/crypto`). A única dependência nova é o pacote `hkdf` de `golang.org/x/crypto`, que já está no `go.mod`. Nenhum
processo nem contêiner novo (o proxy de IA é um listener do processo atual).

**Storage**: SQLite em WAL. `platform.db` (plataforma) e um `tenant.db` por tenant sob `/data/tenants/<id>/`; diretórios de
trabalho dos ambientes continuam em `/data/workspaces` e `/data/run`. Migrações embutidas separadas para tenant
(`internal/db/migrations`, a partir de `0024`) e para plataforma (`internal/platformdb/migrations`).

**Testing**: `go test` (unidade e integração, com `dbtest`), testes de contrato em `tests/contract` (provedor de IA falso,
Coolify falso com `Stop`/`Start`, gateway), `tests/integration`, `tests/memory/rss_test.go`, `vitest` no `web/` e Playwright
em `tests/e2e` (inclui `accessibility.spec.ts` e `i18n_lint.spec.ts`). Roteiro em [quickstart.md](quickstart.md).

**Target Platform**: Linux em contêiner (`deploy/Dockerfile`), com Docker pelo `docker-socket-proxy`; um servidor por
instalação (o spec deixa vários servidores e réplicas fora desta entrega).

**Project Type**: serviço web (backend Go com SPA embutida) mais gateway separado.

**Performance Goals**: tela de operação global em até 3 s com 500 apps e 20 ambientes ligados (SC-005); situação do servidor
atualizada em até 1 min; consumo de IA no relatório em até 5 min (SC-007); atualização de limite vale na próxima admissão;
snapshot do gateway com 500 hosts em tempo igual ao atual.

**Constraints**: plano de controle abaixo de **512 MB** sem ambientes ligados e com a carga máxima (constituição I), agora
também com 50 tenants cadastrados (16 abertos); proxy de IA com acréscimo de latência desprezível (passagem direta, sem
corpo em memória além do necessário); nenhuma chave real de IA em ambiente (SC-008); nenhuma tarefa de um tenant atrasa os
outros em mais de um ciclo (SC-019); todo texto de interface por i18n; WCAG 2.1 AA; credenciais fora de log.

**Scale/Scope**: porte de referência da constituição (200 usuários, 500 apps, 20 ambientes ligados em um servidor) mais
20 tenants na instalação multi-tenant de referência; limites de teste em 50 tenants cadastrados.

## Constitution Check

*GATE: aprovado antes da Fase 0 (com a emenda abaixo) e reavaliado após a Fase 1.*

| Princípio | Veredito | Como o plano atende |
|---|---|---|
| I. Leveza | **Atende, com medição** | sem processo ou contêiner novo: o proxy é um listener do processo atual; bancos de tenant abertos em LRU (`TENANT_DB_OPEN`, `cache_size` menor); o cenário multi-tenant entra em `tests/memory` e o resultado em `docs/release-checklist.md`. Os itens residentes novos estão em Complexity Tracking |
| II. Simplicidade para não técnicos | **Atende** | no standalone o portal não mostra "tenant" (SC-014); a central é para quem opera, não para o perfil `user`; páginas em pt-BR/en-US, Material escuro e WCAG AA, com testes de acessibilidade e `i18n_lint` |
| III. Provisionamento nativo e idempotente | **Atende** | a criação de tenant é uma sequência de passos com estado e retomada (banco, receita padrão, convite, host); suspensão, remoção e conversão também; nenhum valor fixo (domínios vêm de `PUBLIC_URL`/`TENANT_DOMAIN` e da central) |
| IV. Desacoplamento por contrato | **Atende** | `Publisher` ganha `Stop`/`Start` como capacidade opcional (destino sem ela cai no bloqueio do gateway); os apps publicados continuam independentes do plano de controle; o gateway mantém o último estado conhecido; o proxy de IA só está no caminho do **ambiente de edição**, nunca dos apps publicados |
| V. Segurança e governança | **Reforça** | a chave real de IA sai do ambiente; segredos por tenant; ações de super admin e de suporte auditadas (central e tenant); validação do `Host`, dos convites e dos webhooks por tenant; SSRF do proxy tratado (R8) |
| VI. Trabalho do usuário | **Atende** | limite rígido e suspensão desligam de forma **ordenada**; nada é apagado na suspensão; remoção só após retenção e confirmação; a cópia segura do banco na atualização nunca apaga o original |
| VII. Self-hosted e pronto para multi-tenant | **Exige emenda** | o princípio passa a descrever os dois modos; ver abaixo |
| Restrições técnicas | **Exige emenda** | "perfis limitados a admin e user" ganha o perfil de plataforma (super admin); o porte de referência ganha o cenário multi-tenant |
| Fluxo de qualidade | **Atende** | testes de contrato para o proxy, o `Stop` do Coolify e o gateway; integração para migração e ciclo de vida; memória medida antes da entrega; nenhuma credencial em log |

**Gate**: as duas emendas são o **primeiro item de tarefas** (antes de qualquer código) e o plano só segue para
`/speckit-tasks` com elas registradas. Reavaliação após a Fase 1: sem novas violações; o `platform.db` e o proxy de IA
estão justificados em Complexity Tracking.

### Emenda da constituição (v1.3.0)

Versão MINOR (1.2.1 → 1.3.0). Texto proposto:

- **VII. Self-Hosted e Pronto para Multi-Tenant**, substituir o 2º item por: "Todo dado e toda configuração MUST pertencer a
  um tenant (a organização), mesmo quando houver um só. A instalação funciona em dois modos, definidos na instalação:
  *standalone* (um tenant, no domínio principal, em servidor dedicado, que é o modo de qualquer instalação existente) e
  *multi-tenant* (vários tenants em subdomínios, com uma central de administração acima deles). Os dois modos MUST usar o
  mesmo código e a mesma estrutura de dados, e a conversão de standalone para multi-tenant MUST ser possível sem perda de
  dados."
- Acrescentar a **VII**: "Os dados de cada tenant MUST ficar segregados dos demais e da plataforma, e os segredos de cada
  tenant MUST ser protegidos por chave própria derivada da chave mestra da instalação."
- **V**, acrescentar: "A chave real de um provedor de IA MUST NOT ser entregue a um ambiente de edição; todo tráfego de IA
  dos ambientes MUST passar pelo proxy da plataforma, que mede o consumo por app e pessoa."
- **Restrições técnicas**: "perfis limitados a admin e user" passa a "perfis de tenant limitados a admin e user; além deles
  existe, só na plataforma, o perfil super admin (no standalone, acumulado pelo admin da instalação)"; o porte de referência
  ganha "e, no multi-tenant, até 20 tenants na mesma instalação".
- **Governance**: sem mudança.

## Project Structure

### Documentation (this feature)

```text
specs/004-multi-tenant-central/
├── spec.md
├── plan.md              # este arquivo
├── research.md          # Fase 0: decisões R1 a R15
├── data-model.md        # Fase 1: plataforma, tenant e memória
├── quickstart.md        # Fase 1: roteiro de validação
├── contracts/
│   ├── api.md                  # central, plataforma e mudanças na API do tenant
│   ├── ai-proxy.md             # proxy de IA
│   ├── internal-interfaces.md  # banco roteado, sealer, fila, guard, Publisher, snapshot, exportação, agendador
│   └── configuration.md        # variáveis, comandos e compose
├── checklists/requirements.md
└── tasks.md             # Fase 2 (/speckit-tasks; não criado aqui)
```

### Source Code (repository root)

```text
cmd/averitor/
├── main.go                    # modificado: modo, pool de bancos, platform, guard, proxy de IA, tarefas por tenant
└── convert.go, import.go      # novos: `convert-to-multi-tenant`, `tenant import`, `tenant export` e `tenant import-installation`

internal/
├── db/                        # modificado: Conn (interface), routedConn, Pool (LRU), MigrateAll; migrações 0024+ de tenant
├── platformdb/                # novo: platform.db, migrações da plataforma, migração da instalação atual
├── platform/                  # novo: Tenants, Hosts (HostIndex/HostResolver), SuperAdmins, Plans, Invites, Support,
│                              #       Lifecycle (suspender, reativar, renomear, remover), Mode, Convert, Audit, Alerts
├── tenantlimits/              # novo: Guard (admissão), Watchdog (98%), Usage, alertas de 80% e 100%
├── aiproxy/                   # novo: servidor, credenciais, medição (Meter), cota e tetos, relatórios
├── tenantexport/              # novo: Export, Import, ImportInstallation (R16), cópia de pastas de trabalho, inventário de segredos
├── orgctx/                    # modificado: HostResolver
├── secrets/                   # modificado: Keyring, Box, Sealer por contexto
├── auth/                      # modificado: chave de sessão por tenant, sessão bootstrap por convite, sessão de suporte
├── jobs/                      # modificado: SubmitFor, rodízio por tenant, CancelTenant, Snapshot com tenant
├── scheduler/                 # modificado: RegisterPerTenant, job_runs
├── gateway/                   # modificado: Portals, TenantID/Suspended nas rotas, página neutra
├── appaccess/                 # modificado: SnapshotAll (união dos tenants)
├── aikeys/                    # modificado: origin platform, IssueCredential, sem entregar o segredo ao ambiente
├── workspaces/                # modificado: Guard na ligação, credencial de IA, stop_reason, apelido averitor-ai
├── runtime/docker/            # modificado: apelido de rede do Averitor, estatística de memória rápida
├── providers/                 # modificado: Publisher.Stop/Start e capacidade Stop
├── providers/publisher/coolify/ # modificado: Stop/Start
├── metrics/                   # modificado: amostras do servidor na plataforma, resumo running_envs
├── backups/                   # modificado: cópia consistente do tenant.db
├── audit/                     # modificado: via_support e support_email
└── api/                       # modificado: despachante por classe de host; handlers central/, platform/; mudanças em operations, queue, me, ai

web/src/
├── pages/                     # novas: Central*Page, PlatformOperationsPage, PlatformAIPage, UsagePage, SuspendedPage;
│                              #        modificadas: OperationsPage, AIKeysPage, AuditPage
├── components/                # modificado: AdminShell/nav (menus por modo e host)
├── api/                       # novo cliente central/platform
└── i18n/                      # pt-BR.json e en-US.json com os textos novos

tests/
├── contract/                  # novos: aiproxy_test.go, coolify_stop_test.go, gateway_portals_test.go
├── integration/               # novos: legacy_upgrade_test.go, tenant_lifecycle_test.go, isolation_test.go, convert_test.go
├── memory/                    # modificado: cenário multi-tenant
└── e2e/                       # novos: central_tenants.spec.ts, platform_operations.spec.ts, suspended.spec.ts, ai_usage.spec.ts

deploy/                        # modificado: compose (expose 8090, variáveis), README (modos, DNS curinga, conversão)
docs/                          # modificado: release-checklist.md, providers.md
.specify/memory/constitution.md # emenda 1.3.0
```

**Structure Decision**: mantém o projeto único (um binário Go com a SPA embutida e o gateway como subcomando) e acrescenta
pacotes pequenos por responsabilidade, no estilo dos pacotes existentes. Não há novo serviço: a central é a mesma SPA
servida pelo mesmo processo, e o proxy de IA é um listener dele.

## Fases de implementação

A ordem respeita as dependências; cada fase termina com a suíte verde e seu trecho do [quickstart.md](quickstart.md)
passando. O standalone nunca fica quebrado entre fases (é o caminho de todas as instalações atuais).

| Fase | Conteúdo | Histórias | Entrega verificável |
|---|---|---|---|
| **0. Fundações** | emenda da constituição; `db.Conn`, `Pool`, `platformdb`, migração da instalação atual; `Keyring` e `Sealer` por contexto; modo e configuração; `HostResolver` | base de US6 e US8 | Cenário 1 (atualização sem ação manual) e testes do pool; o app atual roda igual |
| **1. Tenants e central** | registro de tenants, hosts, super admins fixos e cadastrados, login da central, convite, sessão por tenant, despachante por host, gateway com `Portals`, páginas da central, standalone sem o conceito de tenant | US1, US2, US8 (P1) | Cenários 2 e 3 |
| **2. Operação e fila globais** | rodízio na fila, `running_envs`, `server_samples`, `/platform/*`, tela global, retirada do card do servidor e do de filas do tenant, ações de desligar e cancelar | US4, US5 | Cenário 5 |
| **3. Limites e planos** | planos, limites efetivos, `Guard`, reservas, proteção do servidor, `Watchdog` de 98%, alertas 80/100%, `UsagePage` | US3 | Cenário 4 |
| **4. Proxy de IA** | credenciais, listener, medição, cota e tetos, relatórios, modelos da plataforma e concessões, migração das chaves existentes | US7 | Cenário 6 |
| **5. Ciclo de vida e portabilidade** | suspensão (com `Stop`/`Start`), reativação, renomeação com alias, remoção com retenção, sessão de suporte, backup/exportação/importação, conversão, **importação de instalações standalone como tenants**, tarefas por tenant | US1, US6, US8 | Cenários 7, 8 e 10 |
| **6. Fechamento** | memória (50 tenants), desempenho, documentação (`deploy/README.md`, checklist, providers), revisão de acessibilidade e i18n | todas | Cenário 9 e a suíte inteira |

## Riscos e mitigação

| Risco | Efeito | Mitigação |
|---|---|---|
| Código que usa `*sql.DB` diretamente fora dos 6 métodos | compilação quebra em pontos isolados | já mapeado (`lock.go`, `main.go` do coletor); trocar pela interface; um teste varre o código por `*sql.DB` de tenant |
| Consulta sem tenant no contexto em uma tarefa antiga | erro em produção | `ErrNoTenant` falha cedo; o adaptador `RegisterPerTenant` cobre as tarefas; testes de integração do agendador |
| Memória com muitos tenants | estoura 512 MB | LRU e `cache_size` menores, medição na Fase 0 antes de seguir |
| Medição de IA em streaming sem `usage` | custo estimado impreciso | `include_usage` injetado; estimativa marcada; SC-007 compara com a fatura real |
| Ambientes ligados na atualização continuam com a chave real | SC-008 só vale após o reinício | alerta "chave antiga" por ambiente; reinício forçado contraria o princípio VI |
| Gateway como ingresso do portal no multi-tenant | gateway parado derruba o portal dos tenants | gateway leve, sem estado e com último snapshot; o standalone não o usa; documentado em `deploy/README.md` |
| API do Coolify para parar e iniciar app | `Stop` não funcionar como esperado | contrato falso + conferência na documentação; destino sem `Stop` cai no bloqueio do gateway |
| Corrida entre o `Guard` e o estado real do ambiente | limite ultrapassado | reservas sob mutex por tenant, expiração e reconciliação por minuto; teste de concorrência |
| Cookie com `Domain` | sessão vaza entre subdomínios | teste que varre todos os `Set-Cookie`; chave de sessão por tenant como segunda barreira |
| Importar instalações em produção: dono dos arquivos copiados, `data_path` absoluto, webhooks antigos | trabalho perdido ou webhooks quebrados | origem **só leitura** e intacta (hash antes e depois); ensaio com a instalação de teste; cópia conferida por app; relatório de webhooks pendentes; origem parada, não removida, até a validação |
| Duas instalações com a mesma `SECRET_KEY` ou com a chave perdida | segredos não abrem na importação | chave da origem informada por arquivo; sem ela os segredos entram na lista de recadastro e nada é perdido |

## Complexity Tracking

| Item acrescentado | Por que é necessário | Alternativa mais simples rejeitada |
|---|---|---|
| Segundo banco (`platform.db`) | tenants, super admins, planos, fila de operação, consumo agregado e auditoria da central não pertencem a nenhum tenant (FR-030) | guardar na base de um tenant: acopla a plataforma a um tenant e quebra a remoção e a exportação por arquivo |
| Um arquivo SQLite por tenant com cache LRU de conexões | segregação, backup, exportação e remoção por tenant (FR-027); isolamento contra vazamento por filtro esquecido | um banco só com `org_id`: não isola nem exporta por arquivo |
| Proxy de IA no processo (listener novo, `:8090`) | medir por app e proteger a chave real é impossível sem um ponto único (FR-031, FR-032); memória acrescentada pequena (passagem direta) | medir no ambiente: não confiável; proxy em outro contêiner: um processo residente a mais, contra o princípio I |
| Rede: apelido `averitor-ai` do Averitor nas redes dos ambientes | caminho do ambiente até o proxy sem passar pelo ingresso e sem juntar redes de ambientes | publicar o proxy no ingresso: expõe o proxy à internet |
| Tarefa `reselar-segredos` e tentativa dupla de chaves | manter SC-010 (zero ação manual) e abrir caminho para a rotação da chave mestra | exigir recadastro dos segredos na atualização: ação manual para todo cliente |
| Mutex e reservas por tenant no `Guard` | limite correto sob pedidos simultâneos (FR-016) | contagem sem reserva: ultrapassa o limite na corrida |
| `Watchdog` de memória a cada 10 s | encerrar em 98% de forma ordenada antes do corte do kernel (FR-020a); o coletor de 30 s é lento demais | confiar no OOM do Docker: encerra a 100%, sem aviso e sem salvar |
