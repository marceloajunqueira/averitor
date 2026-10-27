# Implementation Plan: Servidor por tenant, cotas e operação na central

**Branch**: `006-tenant-hosts-quotas` | **Date**: 2026-10-27 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/006-tenant-hosts-quotas/spec.md`

## Summary

A central já cadastra servidores (spec 005) e já isola tenants (spec 004), mas decide **ambiente por ambiente** onde rodar,
não tem **cota por tenant** e não tem **tela de operação própria**. Esta funcionalidade muda a unidade de colocação do multi-tenant
para o **tenant**, entrega a cota que a 004 deixou pendente e dá à central a sua operação e o seu menu. A abordagem, detalhada
em [research.md](research.md):

- **Servidor do tenant** (`tenants.host_id`, R1/R2): no multi-tenant o `Placer` da 005 só considera o servidor do tenant (sem escolha
  por folga entre servidores). Servidor *disponível* ou *esvaziando* aceita os ambientes do tenant; *indisponível*, *perdido*, *desativado*
  ou com agente incompatível seguem as recusas da 005. Em standalone nada muda (`Placer.PerTenant=false`).
- **Cota por tenant** (`tenant_limits`, R3/R4): memória, CPU, ambientes ligados e a admissão de ligação entram **dentro da transação de
  reserva** que a 005 já usa (`host_placements` ganha `cpu_millis`), o que torna o limite à prova de pedidos simultâneos sem criar
  reservas em memória. O disco usa a última medição agregada (`tenant_usage`, atualizada a cada 30 s) e os apps criados são contados ao vivo
  sob um bloqueio por tenant, no mesmo ponto de admissão. Mensagens de recusa dizem qual limite, o uso e o máximo.
- **Mover o tenant inteiro** (R6/R7/R8): um orquestrador (`TenantMoveService`) sobre a cópia conferida da 005, com **fila global de uma
  movimentação por vez**, manutenção do tenant, desligamento ordenado, cópia de **dados e backups** de cada app (a partir do servidor onde ele está), **troca atômica** do servidor
  só quando tudo conferiu, limpeza só após confirmação e recuperação na subida.
- **Operação da central** (R9/R10): servidores com CPU e histórico de 24 h (`host_samples`, gravado pela verificação de saúde de 30 s) e
  tenants com consumo agregado (`tenant_usage`); o detalhe por ambiente reaproveita a API de operação global existente.
- **Operação do tenant no multi-tenant** (R11): resposta com `quota` e **sem** `server`; standalone intacto.
- **Menu lateral da central** (R13): estilos do `AdminShell` extraídos para um módulo compartilhado e um `CentralShell` com o mesmo padrão.
- **Agente só aceita a central** (R12): `AGENT_ALLOW_CIDR` opcional; recusa `origin_forbidden` antes do token e mensagem própria no teste.

Instalações standalone e multi-tenant **sem servidores remotos** atualizam sem ação: as tabelas novas ficam vazias, o servidor de cada tenant
é o local, e a cota só passa a valer quando o super admin define algum limite.

## Technical Context

**Language/Version**: Go 1.26 (servidor, agente, cliente do agente); TypeScript 5, Lit 3, Material Web 2 (`web/`).

**Primary Dependencies**: nenhuma nova. `internal/platformdb` (SQLite), `internal/wshosts` (colocação, movimentação, saúde), `internal/platform`
(tenants, alertas, auditoria), `internal/runtime/docker` (exportação e importação de pastas), `net/netip` (origens do agente).

**Storage**: `platform.db`, migração `0006_tenant_servers_quotas.sql`: colunas `tenants.host_id`, `host_placements.cpu_millis`,
`workspace_hosts.cpus`, `cpu_percent`, `allowed_origins`, `host_moves.tenant_move_id`; tabelas `tenant_limits`, `tenant_usage`,
`tenant_limit_state`, `tenant_moves`, `tenant_move_apps`, `host_samples`. Bancos dos tenants sem mudança.

**Testing**: `go test` (admissão da cota em transação com pedidos concorrentes, máquina de estados da movimentação, fila, recuperação, origem do
agente, migração), contrato (`tests/contract`: agente com origem e `kind=backups`), integração (central + agente em processo, movimentação de um
tenant com 2 apps entre dois hosts falsos, cota ponta a ponta), vitest (medidor, formulários), Playwright (menu lateral, Operação, lista com medidores,
mover tenant, acessibilidade com axe), memória (`tests/memory`: central com 20 tenants e 11 hosts). Validação com servidores reais: manual (quickstart).

**Target Platform**: Linux amd64/arm64, Docker Engine, como a 005.

**Project Type**: serviço web (Go) com front-end Lit embutido; o agente é o subcomando existente.

**Performance Goals**: lista de 50 tenants com medidores < 2 s (SC-004); admissão de ligação com cota < 50 ms; atualização da Operação a cada 30 s;
nenhuma consulta ao vivo a cada tenant ao abrir a lista (lê `tenant_usage`).

**Constraints**: plano de controle < 512 MB com 20 tenants e 11 hosts (SC-010); agente < 50 MB; nenhuma porta nova; nenhuma ação obrigatória na
atualização; `AGENT_ALLOW_CIDR` desligado por padrão; uma movimentação por vez em toda a central.

**Scale/Scope**: porte de referência da constituição (20 tenants, 20 ambientes ligados por servidor) e a meta da 005 (10+ servidores).

## Constitution Check

*GATE: passa antes da pesquisa; reavaliado após o desenho.*

| Princípio | Avaliação |
|-----------|-----------|
| I. Leveza | Nenhum processo residente novo. Dois jobs leves no agendador existente (`uso-tenants` 30 s, `limites-tenant` 60 s) e uma linha de histórico por servidor a cada 30 s; **medir** com 20 tenants e 11 hosts (SC-010). A movimentação roda em segundo plano, um tenant por vez, com a cópia em fluxo (sem carregar pastas em memória). **Passa.** |
| II. Simplicidade para não técnicos | Pessoas e admins de tenant não veem servidores (FR-013, FR-050); o admin do tenant só ganha o card de cota, em linguagem simples. O super admin decide por **tenant**, não por ambiente. **Passa.** |
| III. Provisionamento idempotente | Criar tenant com servidor, trocar de servidor e aplicar cota são idempotentes; a movimentação é retomável por recomeço (cópia interrompida recomeça do zero, como na 005) e nunca altera a origem antes da troca. **Passa.** |
| IV. Desacoplamento por contrato | Cota e colocação entram por interfaces estreitas (`tenantlimits.Admit`, `workspaces.Placer`); o agente ganha só campos aditivos e um parâmetro `kind`. Nada de endereço, domínio ou servidor fixo no código. **Passa.** |
| V. Segurança e governança | Origem autorizada do agente como defesa em profundidade (recusa antes do token, sem revelar se o token estava certo); ações de super admin auditadas, sem segredos; o servidor nunca aparece para pessoas de tenant; manutenção do tenant recusa ligar e criar. **Passa.** |
| VI. O trabalho nunca se perde | Cópia conferida (arquivos, bytes, sha256) de dados **e backups**; origem intacta até a confirmação; falha ou cancelamento não muda nada; recuperação na subida remove só o destino ainda não ativo. Corrige uma lacuna da 005 (a confirmação da limpeza apagava backups que a movimentação não copiava): a cópia agora os leva. **Passa.** |
| VII. Self-hosted e multi-tenant | O servidor por tenant é só do multi-tenant; standalone mantém a colocação por ambiente da 005. **Passa.** |
| Restrições técnicas | Só tráfego web; nenhuma porta nova; porte de referência de 20 tenants medido. **Passa.** |

**Reavaliação pós-desenho**: sem violações. O ponto de atenção é o ordenamento no `Placer`: a cota e a manutenção do tenant são checadas **antes**
da escolha do servidor e dentro da mesma transação; os testes de concorrência cobrem isso (R3).

## Project Structure

### Documentation (this feature)

```text
specs/006-tenant-hosts-quotas/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── central-api.md      # rotas novas e alteradas da central e da operação do tenant
│   └── agent-api.md        # delta do agente: origem autorizada, kind=backups, CPU no status
├── checklists/requirements.md
└── tasks.md                # /speckit-tasks
```

### Source Code (repository root)

```text
internal/
├── platformdb/migrations/0006_tenant_servers_quotas.sql   # colunas e tabelas novas + backfill do servidor do tenant
├── tenantlimits/                       # (doc.go já existe)
│   ├── limits.go                       # Limits, Usage, Admit (regra pura, testável), LimitError
│   ├── store.go                        # CRUD de tenant_limits + auditoria; View para a UI
│   ├── usage.go                        # job uso-tenants: tenant_usage a cada 30 s
│   ├── alerts.go                       # job limites-tenant: faixas 80/100, sobrealocação por servidor
│   └── guard.go                        # AdmitCreate (apps criados + manutenção), contagem sob bloqueio por tenant
├── wshosts/
│   ├── placement.go                    # reserve(): PerTenant, cota, manutenção; cpu_millis
│   ├── tenantmove.go                   # TenantMoveService: fila, manutenção, cópia, troca atômica, limpeza, recuperação
│   ├── move.go                         # copyApp extraído de run (reuso); kind data|backups
│   ├── samples.go                      # host_samples (gravar, ler 24 h, expurgar)
│   ├── health.go                       # grava amostra e CPU a cada verificação
│   └── view.go                         # tenants por servidor
├── platform/
│   ├── tenants.go                      # Create(HostID, Limits); Guard de suspensão/remoção durante a movimentação
│   └── tenantview.go                   # linha da lista: servidor, uso, limites, movimentação (lê as tabelas novas)
├── runtime/docker/
│   ├── transfer.go                     # Export/ImportData com kind (data|backups); manifesto por tipo
│   └── status.go                       # CPUs e % de CPU do host
├── agent/ , agentwire/ , agentclient/  # origem autorizada, kind, CPU no status, ErrOriginForbidden
├── apps/service.go                     # AdmitCreate antes de criar o app
├── workspaces/service.go               # Placer.Place recebe CPU; erros de cota e de manutenção viram recusas amigáveis
├── api/
│   ├── central_tenants_handlers.go     # lista com uso/limites/servidor; create com hostId e limites
│   ├── central_limits_handlers.go      # GET/PUT limites, sobrealocação
│   ├── central_moves_handlers.go       # preview, iniciar, fila, cancelar, confirmar limpeza, reatribuir servidor
│   ├── central_ops_handlers.go         # /central/operations (servidores + tenants) e histórico de servidor
│   ├── operations_handlers.go          # multi-tenant: quota no lugar de server
│   ├── platform_ops_handlers.go        # hostId/hostName por ambiente
│   └── hosts_handlers.go               # allowedOrigins; rotas por ambiente e regras recusadas no multi-tenant
cmd/averitor/
├── main.go , hosts.go                  # fiação: PerTenant, jobs, TenantMoveService, guards
└── agent.go                            # AGENT_ALLOW_CIDR
web/src/
├── components/
│   ├── shell-styles.ts                 # CSS do menu lateral, extraído do AdminShell
│   ├── meter.ts                        # medidor acessível (valor + proporção + estado em texto)
│   ├── QuotaCard.ts                    # card de cota (operação do tenant e página do tenant na central)
│   ├── TenantServerPanel.ts            # servidor do tenant, resumo, fila e progresso da movimentação, limpeza
│   └── HostsPanel.ts                   # no multi-tenant lista tenants por servidor (sem ambientes avulsos)
├── central/
│   ├── CentralShell.ts                 # menu lateral
│   ├── CentralApp.ts                   # usa o shell; rota nova `operations`
│   ├── CentralOperationsPage.ts        # cards de servidores, tenants e ambientes
│   ├── CentralTenantsPage.ts           # medidores, servidor e formulário com servidor e cota
│   ├── CentralTenantPage.ts            # seção de cota e de servidor
│   └── api.ts
├── pages/OperationsPage.ts             # card de cota; sem servidor quando há quota
└── i18n/{pt-BR,en-US}.json
tests/
├── contract/ , integration/ , e2e/ , memory/
```

**Structure Decision**: o back-end estende `wshosts` (colocação e movimentação, que já tem as peças certas) e usa `tenantlimits`, o pacote que a 004
reservou, para a regra da cota; a leitura agregada para a central fica em `platform` (que já é dono dos tenants). O front-end separa um módulo de estilos do
menu lateral para o `AdminShell` e o `CentralShell` não divergirem.

## Complexity Tracking

> Sem violações da constituição. Itens que merecem justificativa:

| Item | Por que é necessário | Alternativa mais simples rejeitada porque |
|------|---------------------|-------------------------------------------|
| Seis tabelas novas no `platform.db` | cota, uso agregado, estado dos alertas, movimentação do tenant (e seus apps) e histórico de servidor são dados distintos com ciclos de vida diferentes | Guardar tudo em JSON numa só tabela impediria a admissão transacional, o índice de "uma movimentação ativa" e a leitura barata da lista |
| `tenant_usage` (instantâneo a cada 30 s) | a lista de tenants e a admissão de disco não podem consultar cada banco de tenant ao vivo (SC-004) | Consulta ao vivo por tenant a cada abertura cresce com o número de tenants e de ambientes |
| Copiar também os **backups** na movimentação | SC-002 e a constituição (VI) exigem que nada se perca; a 005 só copiava a pasta e a limpeza apagava os backups | Não copiar e não apagar deixaria backups órfãos no servidor antigo, sem como listá-los ou restaurá-los pelo tenant |
