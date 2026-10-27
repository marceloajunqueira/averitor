# Modelo de dados: Servidor por tenant, cotas e operação na central

Tudo em `platform.db`, migração `internal/platformdb/migrations/0006_tenant_servers_quotas.sql`, **aditiva** (nenhuma coluna existente muda; reverter a
imagem funciona). Os bancos dos tenants não mudam. Tempos em RFC 3339; tamanhos em bytes, exceto onde o nome diz `_mb`.

## Alterações em tabelas existentes

| Tabela | Coluna | Tipo | Observação |
|--------|--------|------|------------|
| `tenants` | `host_id` | `TEXT` nulo | servidor do tenant; `NULL` = local. Sem `REFERENCES` (limite do `ADD COLUMN` no SQLite). Backfill: servidor mais frequente nas colocações do tenant, senão `local`. Só é usada no multi-tenant. |
| `host_placements` | `cpu_millis` | `INTEGER NOT NULL DEFAULT 0` | CPU reservada do ambiente (limite efetivo da receita × 1000), gravada em `Place`; base da cota de CPU. As colocações existentes são preenchidas **na subida** a partir dos recursos efetivos do app (como o backfill da 005); até lá contam 0. |
| `workspace_hosts` | `cpus` | `INTEGER NOT NULL DEFAULT 0` | núcleos do servidor (do status) |
| `workspace_hosts` | `cpu_percent` | `REAL NOT NULL DEFAULT 0` | uso de CPU da máquina, 0–100 (do status) |
| `workspace_hosts` | `allowed_origins` | `TEXT NOT NULL DEFAULT ''` | origens autorizadas informadas ao cadastrar (só para montar `AGENT_ALLOW_CIDR`; o agente é quem impõe) |
| `host_moves` | `tenant_move_id` | `TEXT` nulo | liga a linha por app (limpeza da 005) à movimentação do tenant |

## Tabelas novas

### `tenant_limits` — cota do tenant (FR-020)

| Coluna | Tipo | Regra |
|--------|------|-------|
| `tenant_id` | `TEXT PRIMARY KEY` | |
| `memory_mb` | `INTEGER` nulo | ≥ 1; `NULL` = sem limite |
| `cpu_millis` | `INTEGER` nulo | ≥ 1 (1000 = 1 núcleo) |
| `disk_mb` | `INTEGER` nulo | ≥ 1 |
| `max_running` | `INTEGER` nulo | ≥ 1 |
| `max_created` | `INTEGER` nulo | ≥ 1 |
| `updated_at`, `updated_by` | `TEXT` | auditoria resumida (a trilha completa fica em `platform_audit`) |

Sem linha = sem nenhum limite. Uma linha com todas as colunas nulas equivale a nenhuma.

### `tenant_usage` — instantâneo de consumo (R4)

| Coluna | Tipo | Observação |
|--------|------|------------|
| `tenant_id` | `TEXT PRIMARY KEY` | |
| `mem_bytes`, `cpu_millis` | `INTEGER` | uso **real** dos ambientes ligados (última amostra) |
| `disk_bytes` | `INTEGER` | soma da última medição de cada app, ligado ou não |
| `running`, `created` | `INTEGER` | ambientes ligados/ligando e apps do tenant |
| `measured_at` | `TEXT` | vazio = "medindo" |

O **reservado** (memória, CPU, ligados) não é guardado: é a agregação de `host_placements` por tenant no momento da leitura.

### `tenant_limit_state` — faixa de alerta já avisada (R5)

`(tenant_id, limit) PRIMARY KEY`, `limit ∈ {memory, cpu, disk, running, created}`, `band INTEGER` (0, 80, 100), `updated_at`.

### `tenant_moves` — movimentação do tenant (R6)

| Coluna | Tipo | Observação |
|--------|------|------------|
| `id` | `TEXT PRIMARY KEY` | |
| `tenant_id` | `TEXT NOT NULL` | |
| `from_host`, `to_host` | `TEXT NOT NULL` | |
| `state` | `TEXT NOT NULL` | `queued`, `stopping`, `copying`, `awaiting_cleanup`, `done`, `failed`, `canceled` |
| `apps_total`, `apps_done` | `INTEGER` | |
| `bytes_total`, `bytes_copied` | `INTEGER` | progresso total (dados + backups) |
| `summary` | `TEXT` JSON | o resumo mostrado na confirmação (ambientes, disco, ligados) |
| `actor_id`, `error` | `TEXT` | motivo sem segredos |
| `queued_at`, `started_at`, `finished_at` | `TEXT` | |

Índices: `UNIQUE (tenant_id) WHERE state IN ('queued','stopping','copying')` (uma ativa por tenant) e
`UNIQUE ((1)) WHERE state IN ('stopping','copying')` (**uma** em andamento em toda a central, FR-009a). Um tenant em `awaiting_cleanup` não aceita
nova movimentação até a limpeza (checado no serviço).

### `tenant_move_apps` — andamento por app

`(move_id, app_id) PRIMARY KEY`; `from_host TEXT NOT NULL` (o servidor **onde o app está**, que pode diferir do servidor do tenant em tenants com colocação mista); `state ∈ {pending, copying, copied, switched, failed, canceled}`; `data_bytes`, `backup_bytes`, `files`, `error`.
`copied` = pasta já gravada no destino mas **ainda não ativa** (a colocação segue na origem); é o que a recuperação e a falha precisam limpar.

### `host_samples` — histórico de servidor (R9)

`(host_id, ts) PRIMARY KEY`, `mem_used`, `mem_total`, `disk_used`, `disk_total`, `cpu_percent REAL`. Uma linha por verificação de saúde (30 s); a tela
lê 24 h; expurgo diário acima de 7 dias.

## Estados e transições

```text
tenant_moves:   queued ──► stopping ──► copying ──► awaiting_cleanup ──► done
                  │            │            │              (confirmação do super admin)
                  └────────────┴────────────┴──► canceled | failed      (a origem nunca foi alterada)

tenant_move_apps: pending ─► copying ─► copied ─► switched      (switched = troca atômica do tenant)
                                   └──────────► failed | canceled  (copied é removido do destino)

host_placements.state: placed ─► moving (enquanto o tenant tem movimentação ativa) ─► placed (no destino, ou de volta à origem)
```

- **Manutenção** do tenant = existe `tenant_moves` em `queued`/`stopping`/`copying` para ele (`queued` já bloqueia ligar e criar, para o resumo de espaço
  não ficar obsoleto). `reserve`, `Guard.AdmitCreate`, `Tenants.Suspend` e `Tenants.Remove` consultam isso (`MovingError`/`tenant.moving`).
- **Troca atômica**: numa transação, para todos os apps: `host_placements.host_id = to`, `state='placed'`, `running=0`, `pending_since=NULL`; `tenants.host_id = to`;
  `tenant_move_apps.state='switched'`; `tenant_moves.state='awaiting_cleanup'`; uma linha `host_moves` por app em `awaiting_cleanup` (limpeza da 005).
- **Limpeza** (`ConfirmCleanup`): por app, só apaga pasta e backups no servidor de origem se `host_placements.host_id = to_host`; `host_moves` e `tenant_moves`
  vão a `done`. `CleanupPending(appID)` (remoção do app) continua valendo.

## Regras de validação

- **Limites**: inteiros ≥ 1 ou vazios. Salvar um limite abaixo do uso atual é permitido (FR-024): marca `overLimit` e só impede novas ligações e criações.
  Um limite de memória ou CPU menor que o que **um** ambiente reserva faz esse ambiente nunca ligar; a recusa explica isso (`tenant.limit.memory` com
  `needs > max`).
- **Servidor do tenant**: só um servidor `available` (ou o local) pode ser escolhido na criação ou como destino; `draining`, `disabled`, `lost` e
  indisponível são recusados como **destino** (FR-011), mas **continuam servindo** o tenant que já vive neles, exceto `lost`/indisponível/incompatível, que
  seguem as recusas da 005.
- **Mover**: tenant `active` ou `suspended`; destino diferente da origem (apps já no destino não são copiados) e com espaço em disco (limite de segurança) para dados + backups de todos os apps (cada um medido no servidor onde está),
  já descontando o que as movimentações ativas e na fila ainda vão ocupar no mesmo destino; nenhuma movimentação ativa ou aguardando limpeza para o tenant.
- **Reatribuir** (servidor perdido, sem cópia): só quando o servidor atual do tenant está `lost`; destino `available`; as colocações no servidor perdido são
  apagadas (`Forget`) para os ambientes serem recriados vazios a partir do Git (comportamento da 005 por app), e `tenants.host_id` muda.
- **Origem autorizada** (`allowed_origins`): lista de IPs/CIDRs válidos (`netip`), no máximo 16, sem espaços; vazio = desligado.

## Relações

```text
tenants (host_id) ─► workspace_hosts.id            tenant_limits / tenant_usage / tenant_limit_state ─► tenants.id
tenants ─► host_placements (por app) ─► workspace_hosts.id
tenant_moves ─► tenants.id, workspace_hosts (from/to) ─► tenant_move_apps ─► host_moves (por app, na troca)
host_samples ─► workspace_hosts.id
```
