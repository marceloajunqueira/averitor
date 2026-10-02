-- Provisionamento, alertas, varreduras, métricas e auditoria.

CREATE TABLE provisioning_runs (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES orgs(id),
  app_id      TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL CHECK (kind IN ('create', 'update_recipe', 'delete')),
  state       TEXT NOT NULL CHECK (state IN ('pending', 'running', 'done', 'failed')),
  started_at  TEXT NOT NULL,
  finished_at TEXT
);

CREATE TABLE provisioning_steps (
  id            TEXT PRIMARY KEY,
  run_id        TEXT NOT NULL REFERENCES provisioning_runs(id) ON DELETE CASCADE,
  seq           INTEGER NOT NULL,
  name          TEXT NOT NULL,
  state         TEXT NOT NULL CHECK (state IN ('pending', 'running', 'done', 'failed')),
  output        TEXT NOT NULL DEFAULT '{}',
  error_code    TEXT NOT NULL DEFAULT '',
  error_message TEXT NOT NULL DEFAULT '',
  attempts      INTEGER NOT NULL DEFAULT 0,
  updated_at    TEXT NOT NULL,
  UNIQUE (run_id, seq)
);

CREATE TABLE alerts (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES orgs(id),
  kind        TEXT NOT NULL CHECK (kind IN (
                'ai_key_invalid', 'publication_failed', 'secret_exposed',
                'capacity_full', 'provider_error', 'disk_limit')),
  app_id      TEXT REFERENCES apps(id) ON DELETE CASCADE,
  severity    TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low', 'medium', 'high')),
  message_key TEXT NOT NULL,
  params      TEXT NOT NULL DEFAULT '{}',
  created_at  TEXT NOT NULL,
  read_at     TEXT,
  read_by     TEXT REFERENCES users(id)
);
CREATE INDEX alerts_unread ON alerts(org_id) WHERE read_at IS NULL;

CREATE TABLE scan_results (
  id            TEXT PRIMARY KEY,
  app_id        TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  scanned_at    TEXT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('clean', 'findings')),
  trigger       TEXT NOT NULL CHECK (trigger IN ('push', 'daily')),
  finding_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE metrics_samples (
  ts           TEXT NOT NULL,
  scope        TEXT NOT NULL CHECK (scope IN ('server', 'workspace')),
  workspace_id TEXT,
  mem_bytes    INTEGER NOT NULL DEFAULT 0,
  cpu_millis   INTEGER NOT NULL DEFAULT 0,
  disk_bytes   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX metrics_ts ON metrics_samples(ts);

CREATE TABLE audit_log (
  id            TEXT PRIMARY KEY,
  org_id        TEXT NOT NULL REFERENCES orgs(id),
  ts            TEXT NOT NULL,
  actor_user_id TEXT,
  action        TEXT NOT NULL,
  target_type   TEXT NOT NULL DEFAULT '',
  target_id     TEXT NOT NULL DEFAULT '',
  details       TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_ts ON audit_log(org_id, ts);
