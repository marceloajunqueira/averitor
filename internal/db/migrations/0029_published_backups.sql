-- Spec 007: backup e monitoramento dos apps publicados. Migração aditiva, exceto metrics_samples, recriada só para o CHECK aceitar 'published'.

-- Configuração por app publicado. Sem linha = padrão (backup ligado, limite do tenant/instalação).
CREATE TABLE published_backup_settings (
  app_id      TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
  enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  limit_bytes INTEGER CHECK (limit_bytes IS NULL OR limit_bytes > 0),
  updated_at  TEXT NOT NULL
);

-- Situação atual de cada app publicado (sobrescrita a cada operação).
CREATE TABLE published_backup_state (
  app_id            TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
  coverage          TEXT NOT NULL DEFAULT 'none' CHECK (coverage IN ('full', 'only_env', 'none', 'unmanaged')),
  coverage_reason   TEXT NOT NULL DEFAULT '' CHECK (coverage_reason IN ('', 'not_found_here', 'over_limit', 'no_volumes_access', 'disabled', 'publisher_unsupported')),
  last_ok_at        TEXT,
  last_error        TEXT NOT NULL DEFAULT '',
  last_error_at     TEXT,
  volumes_bytes     INTEGER,
  measured_at       TEXT,
  busy_op           TEXT NOT NULL DEFAULT '' CHECK (busy_op IN ('', 'backup', 'restore')),
  monitoring        TEXT NOT NULL DEFAULT 'unavailable' CHECK (monitoring IN ('ok', 'unavailable')),
  monitoring_reason TEXT NOT NULL DEFAULT '',
  state             TEXT NOT NULL DEFAULT 'unknown' CHECK (state IN ('running', 'stopped', 'unknown')),
  updated_at        TEXT NOT NULL
);

-- Histórico de execuções (90 dias). Sem cascata: o histórico sobrevive à exclusão do app até a poda.
CREATE TABLE published_backup_runs (
  id          TEXT PRIMARY KEY,
  app_id      TEXT NOT NULL,
  kind        TEXT NOT NULL CHECK (kind IN ('auto', 'manual', 'pre-restore', 'restore')),
  status      TEXT NOT NULL CHECK (status IN ('running', 'ok', 'failed')),
  started_at  TEXT NOT NULL,
  finished_at TEXT,
  bytes       INTEGER NOT NULL DEFAULT 0,
  destination TEXT NOT NULL DEFAULT '',
  error       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX published_backup_runs_app ON published_backup_runs(app_id, started_at);

-- metrics_samples passa a aceitar scope 'published' (workspace_id guarda o id do app). O SQLite não altera CHECK: recria e copia tudo.
CREATE TABLE metrics_samples_new (
  ts           TEXT NOT NULL,
  scope        TEXT NOT NULL CHECK (scope IN ('server', 'workspace', 'published')),
  workspace_id TEXT,
  mem_bytes    INTEGER NOT NULL DEFAULT 0,
  cpu_millis   INTEGER NOT NULL DEFAULT 0,
  disk_bytes   INTEGER NOT NULL DEFAULT 0
);
INSERT INTO metrics_samples_new (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes)
  SELECT ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes FROM metrics_samples ORDER BY rowid;
DROP TABLE metrics_samples;
ALTER TABLE metrics_samples_new RENAME TO metrics_samples;
CREATE INDEX metrics_ts ON metrics_samples(ts);
