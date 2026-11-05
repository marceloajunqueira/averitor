# Modelo de dados: Backup dos apps publicados

Aditivo: tabelas novas ficam vazias em instalações sem apps publicados; nada existente é alterado, exceto o layout de pastas dos backups
de workspace (migração R6 da [pesquisa](research.md)).

## Banco do tenant — `0029_published_backups.sql`

### `published_backup_settings` (uma linha por app publicado; criada na primeira publicação ou no primeiro ciclo)

| Campo | Tipo | Regra |
|---|---|---|
| `app_id` | TEXT PK | FK `apps.id`; `ON DELETE CASCADE` não apaga arquivos externos (FR-017) |
| `enabled` | INTEGER | padrão **1** (FR-012); 0 = desligado, nada é copiado |
| `limit_bytes` | INTEGER NULL | exceção por app do limite de volumes; NULL = vale o do tenant/padrão (FR-022/023) |
| `updated_at` | TEXT | RFC 3339 |

### `published_backup_state` (situação atual por app; sobrescrita a cada operação)

| Campo | Tipo | Regra |
|---|---|---|
| `app_id` | TEXT PK | FK `apps.id` |
| `coverage` | TEXT | `full` \| `only_env` \| `none` \| `unmanaged` (FR-013) |
| `coverage_reason` | TEXT | `` \| `not_found_here` \| `over_limit` \| `no_volumes_access` \| `disabled` \| `publisher_unsupported` |
| `last_ok_at` | TEXT NULL | último backup concluído **e verificado** (FR-018) |
| `last_error` / `last_error_at` | TEXT NULL | motivo legível; limpo no próximo sucesso |
| `volumes_bytes` | INTEGER NULL | última medição (FR-021) |
| `measured_at` | TEXT NULL | quando mediu |
| `busy_op` | TEXT | `` \| `backup` \| `restore` (reavaliado na subida: operação interrompida vira falha com tentativa nova) |

A **lista de backups** não tem tabela: vem dos arquivos no destino (como `backups.Service.list`), o que mantém uma única fonte da verdade
e permite restaurar numa instalação reconstruída. O nome do arquivo guarda tipo e instante: `<yyyymmddThhmmssZ>-<auto|manual|pre-restore>.avpub`.

### `published_backup_runs` (histórico de execuções, FR-010; podado após 90 dias)

| Campo | Tipo | Regra |
|---|---|---|
| `id` | TEXT PK | ULID |
| `app_id` | TEXT | FK `apps.id` (sem apagar em cascata) |
| `kind` | TEXT | `auto` \| `manual` \| `pre-restore` \| `restore` |
| `status` | TEXT | `running` \| `ok` \| `failed` |
| `started_at` / `finished_at` | TEXT | RFC 3339 |
| `bytes` | INTEGER | tamanho do arquivo (0 em restauração) |
| `destination` | TEXT | nomes dos destinos |
| `error` | TEXT | motivo legível quando `failed` (nunca valores de variáveis) |

### Estados de um backup / restauração (idempotentes, Princípio III)

`pendente → em andamento → (medindo, copiando volume n/N, variáveis, cifrando, enviando) → concluído | falhou`. `.tmp` escondido até o fim;
reexecutar um backup do mesmo instante substitui o destino (nomes iguais), nunca duplica.

## `platform.db` — `0008_volume_limits.sql`

| Alteração | Regra |
|---|---|
| `tenants.volume_limit_bytes INTEGER NULL` | exceção por tenant; NULL = padrão global |
| `tenants.backup_folder TEXT NULL` | nome da pasta do tenant no destino (slug no primeiro uso; **não muda** ao renomear o slug em S3/local; Drive é renomeado) |
| `platform_settings.volume_limit_default_bytes` (chave) | padrão global; 5 GB quando ausente |
| `platform_settings.backup_layout` (chave) | mapa por destino (`padrao` ou id da conexão) → `v1` \| `v2`; controla a migração e a leitura dos dois layouts |
| `platform_settings.volume_limit_contact` (chave) | texto de até 200 caracteres: a quem pedir aumento do limite (aparece na recusa) |

No standalone o padrão e o contato ficam em chaves próprias de `org_settings` (`volume_limit_default_bytes`, `volume_limit_contact`), o layout por destino em `backup_layout` (`padrao`|id da conexão → `v1`|`v2`) e `tenants` não existe.

## Consumo dos apps publicados (FR-028 a FR-031)

- `metrics_samples` (existente) passa a aceitar `scope = 'published'` (`workspace_id` guarda o `appId`); migração `0029` reconstrói a tabela
  para ampliar o `CHECK`, preservando todas as linhas. Campos usados: `mem_bytes`, `cpu_millis` (milésimos de núcleo), `disk_bytes` (última medição `du`).
- `published_backup_state` ganha `monitoring` (`ok` \| `unavailable`) e `monitoring_reason` (mesmos motivos de `coverage_reason`) e `state` (`running|stopped|unknown`).
- Faixa de armazenamento: `band` = 0, 80 ou 100 (percentual de `volumes_bytes` sobre o limite efetivo).

## Estruturas em memória / arquivo

- **Manifesto** (`manifest.json`, dentro do `.avpub`): `{ "version":1, "appId", "createdAt", "kind", "publisher":"coolify", "volumes":[{ "mount":"/app/data", "type":"volume|bind", "name", "bytes", "sha256", "file":"volumes/0.tar" }], "envCount" }`.
- **`env.json`**: `[{ "name", "value", "isSecret" }]` (lista exata de `ListEnv`).
- **`providers.Mount`** (contrato da capacidade opcional): `{ Destination string, Type string, Source string, Name string, ReadOnly bool }`.

## Glossário (nomes na interface)

| Valor interno | Texto na interface |
|---|---|
| `coverage = full` | "Protegido" |
| `coverage = only_env` | "Só variáveis" (com o motivo) |
| `coverage = none` | "Sem cobertura" (com o motivo) |
| `coverage = unmanaged` | "Publicado fora do Averitor" |
| volume persistente | "dados do app" (a palavra "volume" não aparece para o usuário) |

## Relações e regras de validação

- Apps sem publicação gerenciada (`apps.publication` vazio) não têm linha; aparecem como `unmanaged` só na tela (FR-013).
- `limit` efetivo = `published_backup_settings.limit_bytes` ?? `tenants.volume_limit_bytes` ?? padrão global.
- `appId` não pode ser `apps`, `workspaces` nem `averitor-instance` (nomes reservados do layout de pastas).
- Caminho de montagem: absoluto, sem `..`, no máximo 255 caracteres; nome de volume: `[A-Za-z0-9][A-Za-z0-9._-]{0,127}`.
