-- Spec 006: servidor por tenant, cotas por tenant e operação na central. Migração aditiva: nenhuma coluna existente muda.

-- Servidor do tenant (nulo = servidor local). Sem REFERENCES: o SQLite só aceita ADD COLUMN com chave estrangeira se o padrão for NULL
-- e a regra de "nulo = local" é do código.
ALTER TABLE tenants ADD COLUMN host_id TEXT;

-- CPU reservada de cada ambiente (limite efetivo × 1000), base da cota de CPU.
ALTER TABLE host_placements ADD COLUMN cpu_millis INTEGER NOT NULL DEFAULT 0;

ALTER TABLE workspace_hosts ADD COLUMN cpus INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workspace_hosts ADD COLUMN cpu_percent REAL NOT NULL DEFAULT 0;
ALTER TABLE workspace_hosts ADD COLUMN allowed_origins TEXT NOT NULL DEFAULT '';

ALTER TABLE host_moves ADD COLUMN tenant_move_id TEXT;

-- Cota do tenant: inteiros ≥ 1; NULL = sem limite. Sem linha = nenhum limite.
CREATE TABLE tenant_limits (
  tenant_id    TEXT PRIMARY KEY,
  memory_mb    INTEGER CHECK (memory_mb IS NULL OR memory_mb >= 1),
  cpu_millis   INTEGER CHECK (cpu_millis IS NULL OR cpu_millis >= 1),
  disk_mb      INTEGER CHECK (disk_mb IS NULL OR disk_mb >= 1),
  max_running  INTEGER CHECK (max_running IS NULL OR max_running >= 1),
  max_created  INTEGER CHECK (max_created IS NULL OR max_created >= 1),
  updated_at   TEXT NOT NULL,
  updated_by   TEXT NOT NULL DEFAULT ''
);

-- Instantâneo de consumo por tenant (atualizado a cada 30 s). O reservado não é guardado: vem de host_placements.
CREATE TABLE tenant_usage (
  tenant_id   TEXT PRIMARY KEY,
  mem_bytes   INTEGER NOT NULL DEFAULT 0,
  cpu_millis  INTEGER NOT NULL DEFAULT 0,
  disk_bytes  INTEGER NOT NULL DEFAULT 0,
  running     INTEGER NOT NULL DEFAULT 0,
  created     INTEGER NOT NULL DEFAULT 0,
  measured_at TEXT NOT NULL DEFAULT ''
);

-- Faixa de alerta já avisada por tenant e limite.
CREATE TABLE tenant_limit_state (
  tenant_id  TEXT NOT NULL,
  "limit"    TEXT NOT NULL CHECK ("limit" IN ('memory', 'cpu', 'disk', 'running', 'created')),
  band       INTEGER NOT NULL DEFAULT 0 CHECK (band IN (0, 80, 100)),
  updated_at TEXT NOT NULL,
  PRIMARY KEY (tenant_id, "limit")
);

-- Movimentação do tenant inteiro entre servidores.
CREATE TABLE tenant_moves (
  id           TEXT PRIMARY KEY,
  tenant_id    TEXT NOT NULL,
  from_host    TEXT NOT NULL REFERENCES workspace_hosts(id),
  to_host      TEXT NOT NULL REFERENCES workspace_hosts(id),
  state        TEXT NOT NULL CHECK (state IN ('queued', 'stopping', 'copying', 'awaiting_cleanup', 'done', 'failed', 'canceled')),
  apps_total   INTEGER NOT NULL DEFAULT 0,
  apps_done    INTEGER NOT NULL DEFAULT 0,
  bytes_total  INTEGER NOT NULL DEFAULT 0,
  bytes_copied INTEGER NOT NULL DEFAULT 0,
  summary      TEXT NOT NULL DEFAULT '{}',
  actor_id     TEXT NOT NULL DEFAULT '',
  error        TEXT NOT NULL DEFAULT '',
  queued_at    TEXT NOT NULL,
  started_at   TEXT,
  finished_at  TEXT
);
-- uma movimentação ativa por tenant, e uma só em andamento em toda a central
CREATE UNIQUE INDEX tenant_moves_tenant_active ON tenant_moves(tenant_id) WHERE state IN ('queued', 'stopping', 'copying');
CREATE UNIQUE INDEX tenant_moves_one_running ON tenant_moves((1)) WHERE state IN ('stopping', 'copying');
CREATE INDEX tenant_moves_tenant ON tenant_moves(tenant_id, queued_at);

CREATE TABLE tenant_move_apps (
  move_id      TEXT NOT NULL REFERENCES tenant_moves(id),
  app_id       TEXT NOT NULL,
  from_host    TEXT NOT NULL,
  state        TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'copying', 'copied', 'switched', 'failed', 'canceled')),
  data_bytes   INTEGER NOT NULL DEFAULT 0,
  backup_bytes INTEGER NOT NULL DEFAULT 0,
  files        INTEGER NOT NULL DEFAULT 0,
  error        TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (move_id, app_id)
);

-- Histórico de memória, disco e CPU de cada servidor (uma linha por verificação de saúde).
CREATE TABLE host_samples (
  host_id     TEXT NOT NULL,
  ts          TEXT NOT NULL,
  mem_used    INTEGER NOT NULL DEFAULT 0,
  mem_total   INTEGER NOT NULL DEFAULT 0,
  disk_used   INTEGER NOT NULL DEFAULT 0,
  disk_total  INTEGER NOT NULL DEFAULT 0,
  cpu_percent REAL NOT NULL DEFAULT 0,
  PRIMARY KEY (host_id, ts)
);

-- Backfill: o servidor do tenant é onde está a maioria das colocações dele; sem colocações, o servidor local.
UPDATE tenants SET host_id = COALESCE(
  (SELECT p.host_id FROM host_placements p WHERE p.tenant_id = tenants.id GROUP BY p.host_id ORDER BY COUNT(*) DESC, p.host_id LIMIT 1),
  'local');
