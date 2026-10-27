# Pesquisa e decisões: Servidor por tenant, cotas e operação na central

Cada item resolve uma dúvida técnica do plano. Nada aqui contradiz o spec; onde o spec delegou ao plano ("padrão de cota para novos
tenants", "tempo até considerar uma movimentação travada"), a decisão está registrada.

## R1. Onde mora o "servidor do tenant"

- **Decisão**: coluna `tenants.host_id` no `platform.db`, **sem** `REFERENCES` (o SQLite só aceita `ADD COLUMN` com chave estrangeira se o padrão for
  `NULL`) e com `NULL` lido como "servidor local". A migração preenche a coluna com o servidor onde estão as colocações do tenant (o mais frequente)
  ou `local`.
- **Racional**: a decisão é por tenant e precisa ser lida no mesmo banco e na mesma transação da reserva (`host_placements`). Um único campo evita duas
  fontes de verdade.
- **Alternativas**: reaproveitar `host_tenant_rules` com `mode=allow` (rejeitado: o spec o aposenta no multi-tenant e ele permite vários servidores, o
  oposto do desejado); coluna no banco do tenant (rejeitado: a reserva e a movimentação são do `platform.db`).

## R2. Como a colocação passa a respeitar o servidor do tenant

- **Decisão**: `Placer.PerTenant` (ligado só no multi-tenant). Em `reserve`, quando ligado: (1) se o tenant tem movimentação ativa, `MovingError`;
  (2) o único candidato é `tenants.host_id`; (3) `tenantHostOK(h)` aceita `available` e `draining`; `disabled`, `lost`, indisponível e agente
  incompatível usam as recusas da 005 (`NoCapacityError` com motivo, `HostUnavailableError`, `LostError`); (4) a capacidade (memória reservada e disco
  do servidor) continua sendo conferida como na 005, **sem** escolher outro servidor. Standalone (`PerTenant=false`) mantém o código atual.
- **Racional**: reaproveita a reserva transacional da 005 inteira e muda só "quem são os candidatos". Esvaziar não pode parar quem já vive no
  servidor (decisão do esclarecimento), por isso `draining` é aceito para tenants já vinculados e `eligible()` (que o exclui) só vale para tenants
  novos e para destinos de movimentação.
- **Alternativas**: mover a decisão para o serviço de tenants e deixar o `Placer` receber o servidor pronto (rejeitado: a conferência de capacidade
  precisa estar na mesma transação).

## R3. A cota entra na transação de reserva

- **Decisão**: tabela `tenant_limits(tenant_id PK, memory_mb, cpu_millis, disk_mb, max_running, max_created, …)` com `NULL` = sem limite.
  `host_placements` ganha `cpu_millis` (preenchido em `Place` e, para as colocações existentes, no *backfill* da subida a partir dos recursos efetivos do app). Na **mesma transação** de `reserve`, antes de gravar a reserva:
  `reservadoMem = Σ mem_bytes`, `reservadoCPU = Σ cpu_millis` e `ligados = COUNT(*)` das colocações `state='placed'` do tenant com `running=1`
  ou reserva pendente, **excluindo o próprio app**; compara com `tenant_limits` (função pura `tenantlimits.Admit`). O disco usa
  `tenant_usage.disk_bytes` (R4) e **não é reservado**: recusa só quando o total medido já atingiu o limite (`medido ≥ max`), coerente com FR-021 e com "o excesso só impede novas ligações"; o disco do app que vai ligar não é somado de novo porque a pasta dele já está no total medido.
  Os apps **criados** são contados ao vivo (`SELECT COUNT(*) FROM apps` no banco do tenant) sob um `sync.Mutex` por tenant em `tenantlimits.Guard.AdmitCreate`,
  chamado por `apps.Service.Create` (o mesmo ponto checa a manutenção).
- **Racional**: a conexão de escrita do SQLite é única e `reserve` já serializa a escolha; colocar a cota ali dá "nunca ultrapassa" (FR-023) sem
  reservas em memória que precisem ser reconciliadas. A conta é a do spec (FR-021): reservado, não instantâneo; o uso real de CPU nunca decide recusa.
- **Alternativas**: `Guard.AdmitStart` separado com reservas em memória de 5 min (era o desenho da 004): rejeitado por duplicar o que `host_placements`
  já persiste e por exigir reconciliação. Contar o disco ao vivo em cada ligação: rejeitado (leria cada pasta ou cada tabela de métricas).
- **Mensagens**: `LimitError{Limit, Current, Max}` com os códigos `tenant.limit.memory|cpu|disk|running|created`, traduzidos no catálogo; o start recusado deixa o
  ambiente desligado, como as recusas de capacidade da 005 (`asSoftFailure`).

## R4. Uso agregado por tenant (`tenant_usage`)

- **Decisão**: um job do agendador, `uso-tenants` (30 s), registrado com o `per(...)` de `cmd/averitor/main.go` (que no multi-tenant já executa a função **uma vez por tenant**, com o
  `ctx` do tenant; o `Run` trata só o tenant do `ctx`, sem percorrer os demais), grava em `platform.db` uma linha por
  tenant: `mem_bytes` e `cpu_millis` reais (soma das últimas amostras dos ambientes ligados), `disk_bytes` (soma da última medição de cada app, ligado
  ou não), `running`, `created`, `measured_at`. A lista de tenants, o card de cota, o alerta de faixas e a admissão de disco leem essa linha.
  O reservado (memória, CPU, ligados) vem de `host_placements` **na hora** (uma agregação por tenant).
- **Racional**: SC-004 (lista de 50 tenants em < 2 s) e FR-042 pedem leitura sem consulta por tenant; 30 s acompanha a coleta atual.
- **Alternativas**: reaproveitar o cache de 5 s de `PlatformOpsAPI.collect` (rejeitado: só vê ambientes ligados, não o disco dos parados, e percorre
  todos os bancos a cada atualização).

## R5. Alertas de cota e sobrealocação

- **Decisão**: job `limites-tenant` (60 s, registrado com `per(...)`, ou seja, uma execução por tenant com o `ctx` dele) compara, por tenant com limite, uso/limite em **faixas** (0, 80, 100) e grava a faixa em
  `tenant_limit_state(tenant_id, limit, band)`; só alerta ao **subir** de faixa. Alerta ao admin do tenant (serviço de alertas do tenant, sob
  `orgctx`) e ao super admin (`platform_alerts` com `kind='tenant_over_limit'` e `params.band`). Sobrealocação (job **global** `sched.Register`, porque olha todos os tenants de cada servidor): ao salvar um limite e a cada hora, a soma
  dos limites de memória dos tenants de cada servidor contra a capacidade dele (`mem_total × limite%`) gera `limits_overcommit`, sem bloquear.
- **Racional**: `tenant_over_limit` e `limits_overcommit` já existem no `CHECK` de `platform_alerts`; evita reconstruir a tabela outra vez. A
  desduplicação de 24 h de `platform.Alerts` complementa a de faixa.
- **Alternativas**: um `kind` novo por faixa (rejeitado: exigiria copiar `platform_alerts` de novo).

## R6. Mover o tenant inteiro

- **Decisão**: `TenantMoveService` em `wshosts`, sobre uma extração `copyApp` do `MoveService.run` da 005 (exporta, importa para a pasta de preparo,
  confere arquivos/bytes/sha256 e faz `CommitImport` **sem** trocar a colocação). Estados de `tenant_moves`:
  `queued → stopping → copying → awaiting_cleanup → done`, com `failed` e `canceled`. Fluxo:
  1. **Fila**: um *worker* único pega a movimentação `queued` mais antiga; só uma ativa em toda a central (FR-009a). O resumo de espaço de cada pedido
     soma o que as ativas e as da frente ainda vão ocupar no mesmo destino.
  2. **Manutenção** desde `stopping` (e durante a fila ativa): `reserve` devolve `MovingError`, `Guard.AdmitCreate` recusa, `Tenants.Suspend/Remove`
     recusam (`tenant.moving`, FR-009b). As colocações passam a `state='moving'`.
  3. **Desligar** os ambientes ligados reaproveitando a lógica de `tenantlife.Env.suspend` (extraída como `StopTenantEnvs`) e esperando até 10 min que
     todos fiquem parados; senão a movimentação falha antes de copiar.
  4. **Copiar** cada app em sequência (`tenant_move_apps`), **a partir do servidor onde o app está** (`tenant_move_apps.from_host`, que pode diferir do servidor do tenant
     em tenants com colocação mista; apps já no destino não são copiados); progresso em bytes. Pastas já com `CommitImport` no destino **não** são ativas (a colocação
     ainda é a origem).
  5. **Trocar** numa única transação: `host_placements.host_id` de todos os apps, `tenants.host_id`, `tenant_moves.state='awaiting_cleanup'`, linhas
     `host_moves` por app (reaproveita a tela e a limpeza da 005). Tudo desligado, sem religar (FR-006a).
  6. **Falha ou cancelamento** antes da troca: `RemoveDataDir`/`DiscardImport` dos apps já copiados **no destino**, colocações voltam a `placed`,
     manutenção encerrada; a origem nunca foi tocada.
  7. **Limpeza** (`ConfirmCleanup`): só depois da confirmação, apaga pasta e backups antigos de cada app **se a colocação ainda está no destino**
     (mesma regra da 005). Remover o tenant antes apaga também as cópias antigas.
  8. **Recuperação na subida**: `stopping/copying` viram `failed`; o destino de cada app `copied` e ainda não trocado é limpo; manutenção encerrada.
- **Travada**: se `copied_bytes` não mudar por 10 min, o *worker* cancela o app em curso e a movimentação falha com o motivo (decisão do plano; o
  tempo máximo do auxiliar, 4 h, continua como teto absoluto).
- **Alternativas**: movimentar app a app com a 005 e trocar o servidor do tenant no fim (rejeitado: a troca não seria atômica; um app já no destino seria
  ligado lá se alguém o abrisse durante a movimentação).

## R7. Backups na cópia (e uma lacuna da 005)

- **Decisão**: `ExportData`/`ImportData`/`CommitImport`/`DiscardImport` ganham o parâmetro `kind` (`data` = `workspaces/{id}`, `backups` = `backups/{id}`),
  no cliente Docker e nas rotas do agente (`?kind=`; ausente = `data`, compatível). `copyApp` copia e confere os dois. O resumo de espaço soma
  `DiskUsage` + tamanho dos backups de cada app.
- **Racional**: SC-002 e a constituição (VI). Hoje a movimentação por ambiente da 005 só copia a pasta e a confirmação da limpeza apaga os backups da
  origem — perderia backups. Passa a valer para os dois fluxos (o standalone se beneficia).
- **Alternativas**: não apagar os backups na limpeza (rejeitado: ficam órfãos e ocupam disco sem lista nem restauração).

## R8. Desligar os ambientes antes de mover

- **Decisão**: extrair de `tenantlife.Env.suspend` a função `StopTenantEnvs(ctx, tenantID, reason)` (cancela a fila do tenant, `RequestStop` de cada
  ambiente ligado) e usá-la nos dois lugares; o motivo registrado é `tenant_moving`.
- **Racional**: o desligamento já salva o trabalho (rotina de TTL) e passa pela fila.

## R9. Servidores na central: CPU e histórico

- **Decisão**: o status do agente (e do servidor local) ganha `cpus` e `cpuPercent` (aditivos; agente antigo omite e a tela mostra "—"), gravados em
  `workspace_hosts.cpus/cpu_percent` por `RecordStatus`. `Health.Run` grava uma linha em `host_samples(host_id, ts, mem_used, mem_total, disk_used,
  disk_total, cpu_percent)` a cada verificação; a tela lê as últimas 24 h; um expurgo diário apaga o que passa de 7 dias (a retenção padrão de métricas da
  constituição, fixa no `platform.db`; é o que o FR-034 diz). A mesma verificação alerta o super admin (`platform_alerts` `server_capacity`, desduplicação de 24 h)
  quando a memória ou o disco usado passa de `mem_limit_pct`/`disk_limit_pct` do servidor; admins de tenants não recebem.
- **Racional**: reaproveita a verificação de 30 s da 005; nada novo roda. A CPU do host vem de `/proc/stat` por diferença entre leituras (`metrics.HostCPU`,
  já usado), guardada no processo do agente e no do Averitor.

## R10. API da operação da central

- **Decisão**: `GET /api/v1/central/operations` devolve `servers` (visão dos hosts da 005 + CPU) e `tenants` (linha de `tenant_usage` + limites + reservado),
  ordenável e filtrável; `GET /api/v1/central/operations/servers/{id}/history` dá as 24 h. O detalhe por ambiente continua em
  `GET /api/v1/platform/environments` (ganha `hostId` e `hostName`) e o desligamento em `POST /api/v1/platform/environments/{appId}/stop` (já exige motivo e
  audita nas duas pontas). A página consulta a cada 30 s.
- **Racional**: as rotas de ambiente já existem e foram testadas; falta só agregar por tenant e por servidor.

## R11. Operação do tenant no multi-tenant

- **Decisão**: `OperationsAPI` ganha `Quota func(ctx, tenantID) (*tenantlimits.View, bool)` (definido só na fiação multi-tenant). Com ele, a resposta traz
  `quota` e **omite** `server`; o front esconde o card do servidor quando `server` não existe e mostra o `QuotaCard`. Standalone: sem `Quota`, resposta e tela
  idênticas às de hoje.
- **Alternativas**: um endpoint novo para a cota (rejeitado: duas chamadas por abertura da tela).

## R12. Origem autorizada do agente

- **Decisão**: `AGENT_ALLOW_CIDR` (lista separada por vírgula de IP ou CIDR; vazio = desligado). A origem é: o endereço do socket se for público; se o par for
  loopback, privado ou *link-local* (o proxy do host na rede do Docker), vale o **último** item do `X-Forwarded-For` (o que o proxy acrescentou). Fora da lista:
  `403` com `code=origin_forbidden` **antes** de ler o token e sem consumir a cota de falhas. O cliente da central traduz para `ErrOriginForbidden`, e o teste de
  conexão mostra "origem não autorizada". A tela de cadastro aceita o endereço de saída da central (campo `allowedOrigins`, guardado só para montar o valor
  das variáveis de instalação) e mostra `AGENT_ALLOW_CIDR` pronto.
- **Racional**: defesa em profundidade sem depender do Traefik; a heurística do par privado evita confiar em `X-Forwarded-For` quando o agente é alcançado direto.
- **Alternativas**: pedir só o `ipAllowList` do Traefik (já documentado; mantido como recomendação adicional, não substitui).

## R13. Menu lateral da central

- **Decisão**: extrair o CSS do `AdminShell` para `components/shell-styles.ts` e criar `CentralShell` com a mesma estrutura (marca, seções, item atual,
  pessoa/idioma/sair, gaveta em telas estreitas). Itens: Tenants, Operação, Servidores, Super admins, Auditoria, Login, com os ícones já existentes.
  `CentralApp` troca o `<header>` pelo shell; as rotas por *hash* continuam.
- **Racional**: padrão único (FR-060); evita copiar 200 linhas de CSS. O `meter` de `OperationsPage` vira `components/meter.ts` para a lista de tenants e a
  Operação da central.

## R14. O que sai do multi-tenant

- **Decisão**: no multi-tenant, as rotas por ambiente da 005 (`/platform/environments/{appId}/move*`, `GET /platform/hosts/{id}/environments`) e as regras
  (`/platform/tenants/{id}/hosts`) respondem `409` com `host.per_tenant_only`; a UI da central não as chama (lista tenants por servidor; sem
  `TenantHostsRules`). Os registros de `host_tenant_rules` ficam, ignorados. Standalone: sem mudança.
- **Racional**: impede que um caminho antigo quebre a invariante "todos os ambientes do tenant no servidor do tenant".

## R15. Migração e compatibilidade

- **Decisão**: `0006` aditiva: `ALTER TABLE ... ADD COLUMN` (sem `NOT NULL` sem padrão), tabelas novas vazias e o `UPDATE tenants SET host_id` do backfill (R1).
  Reverter a imagem funciona (o migrador ignora migrações a mais, como nas anteriores). Nenhuma tela nova aparece em standalone; no multi-tenant sem
  servidores remotos, o formulário não pergunta o servidor e o menu lateral é a única mudança visível.

## R16. Padrão de cota para novos tenants

- **Decisão (delegada pelo spec)**: **sem limite** por padrão. O formulário de criação traz os campos de cota vazios e opcionais; não existe "padrão da
  instalação".
- **Racional**: preserva o comportamento atual dos tenants existentes e evita impor um número arbitrário; planos (catálogo) ficam para a cobrança.

## R17. Orçamento de memória

- **Decisão**: medir em `tests/memory`: central com 20 tenants e 11 hosts falsos, os dois jobs novos rodando e a movimentação de um tenant simulada;
  critério < 512 MB (SC-010). Custos esperados: 20 linhas de `tenant_usage` + 11 de `host_samples` por 30 s; a movimentação usa *pipe* sem carregar
  arquivos.

## R18. Telas, acessibilidade e idioma

- **Decisão**: textos nos catálogos `pt-BR` e `en-US` (lint existente), medidores com valor numérico e estado em texto (não só cor), foco visível e
  rótulos por tabela, e entrada no teste de acessibilidade (axe) para o menu lateral, a Operação, a lista com medidores e o diálogo de mover tenant, nos
  temas claro e escuro (FR-082).

## Baseline (T002)

Medido em 2026-10-27 antes das mudanças da 006 (`go test ./tests/memory -run 'Hosts|TestAgentStays' -v`): rodada de saúde com 10 hosts falsos ≈ 3 ms, 11 hosts ≈ 4 ms,
40 hosts ≈ 17 ms (cresce de forma proporcional); agente com RSS de pico ≈ 21 MB (orçamento 50 MB); servidor real com dados semeados, dentro do orçamento de 512 MB
(`TestServerStaysUnderMemoryBudgetWithSeededDataAndScanning` verde). A suíte Go completa (`go build`, `go vet`, `go test ./...`) estava verde, assim como vitest (75) e Playwright (118).
