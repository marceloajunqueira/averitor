# Modelo de dados: Hosts de Ambientes

Migração `internal/platformdb/migrations/0005_workspace_hosts.sql` (só `platform.db`; aditiva).

## workspace_hosts

| Coluna | Tipo | Notas |
|--------|------|-------|
| id | TEXT PK | `local` (fixo) ou id gerado |
| kind | TEXT | `local` \| `remote` |
| name | TEXT UNIQUE | nome visível só a super admins |
| address | TEXT | `host:porta` do agente (remoto) |
| fingerprint | TEXT | SHA-256 do certificado do agente (remoto) |
| secret_enc | BLOB | chave privada, certificado e token cifrados (nunca devolvidos) |
| ai_upstream | TEXT | endereço privado do proxy de IA visto pelo host (remoto) |
| state | TEXT | `available` \| `disabled` \| `draining` \| `lost` (a indisponibilidade é derivada, ver `unreachable_since`) |
| accepts_new | INTEGER | 0/1 (host local desativável; derivado do `state` nos demais) |
| mem_limit_pct, disk_limit_pct | INTEGER | 50–99; padrão = limiar de proteção da instalação |
| lost_reason, lost_at | TEXT | preenchidos ao declarar perdido |
| unreachable_since | TEXT NULL | início da indisponibilidade; NULL = alcançável |
| last_error | TEXT | último motivo, **sem** segredos |
| agent_version, api_version, docker_version, arch | TEXT | do último `status` |
| mem_total, disk_total, disk_free, mem_available | INTEGER | do último `status` |
| image_ref, image_digest | TEXT | imagem do ambiente presente |
| checked_at, created_at, updated_at | TEXT | |

Estado exibido: `lost` > `unreachable_since` ≠ NULL → *indisponível* > `draining` > `disabled` > *disponível*.
Transições manuais: disponível ⇄ desativado; disponível/desativado → em esvaziamento → desativado; qualquer → perdido
(irreversível). Remoção só sem colocações.

## host_placements

| Coluna | Tipo | Notas |
|--------|------|-------|
| tenant_id, app_id | TEXT, PK composta | |
| host_id | TEXT FK → workspace_hosts | |
| mem_bytes | INTEGER | limite de memória da receita (com override do app) |
| disk_bytes | INTEGER | limite de disco |
| running | INTEGER | 0/1: reserva de memória só conta ligado |
| pending_since | TEXT NULL | reserva criada e start ainda não confirmado |
| state | TEXT | `placed` \| `moving` \| `lost` |
| placed_at, updated_at | TEXT | |

Índice em `host_id`. Reserva de memória = Σ `mem_bytes` com `running=1` (ou `pending`); reserva de disco = Σ `disk_bytes`
de todas as linhas `placed|moving` (inclui o espaço da cópia no destino enquanto `moving`).

## host_tenant_rules

| Coluna | Tipo | Notas |
|--------|------|-------|
| tenant_id | TEXT | |
| host_id | TEXT | |
| mode | TEXT | `allow` (tenant só pode usar os hosts `allow`) \| `exclusive` (host só aceita estes tenants) |

Sem regra → sem restrição. Vale só para colocações novas (FR-009); a tela marca ambientes fora da regra.

## host_moves

| Coluna | Tipo | Notas |
|--------|------|-------|
| id | TEXT PK | |
| tenant_id, app_id | TEXT | |
| from_host, to_host | TEXT | |
| state | TEXT | `copying` \| `verifying` \| `awaiting_cleanup` \| `done` \| `failed` \| `canceled` |
| files, bytes, sha256 | | manifesto conferido |
| actor_id, error, started_at, finished_at | | |

Um movimento ativo por ambiente (índice único parcial em `state IN ('copying','verifying')`).

## Chaves de configuração (instalação)

`hosts.health_interval` (30 s), `hosts.fail_threshold` (3), `hosts.reconcile_interval` (5 min), `hosts.workers` (8) com os
padrões acima; sem variável de ambiente nova obrigatória. O agente usa: `AGENT_LISTEN`, `AGENT_CERT`, `AGENT_KEY`,
`AGENT_TOKEN`, `AI_UPSTREAM`, `DOCKER_HOST`, `DATA_DIR`, `WORKSPACE_IMAGE` (e `AGENT_IMAGE_PREFIX` opcional para restringir imagens).
