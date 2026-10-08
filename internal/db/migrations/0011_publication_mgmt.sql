-- Gestão da publicação pelo portal (spec 002): visibilidade e liberação por app, variáveis, concessões de acesso,
-- publicações e pushes ao repositório.

-- Apps anteriores a esta migração recebem 'unmanaged' (continuam protegidos fora do Craftero); a criação de app grava 'protected'.
ALTER TABLE apps ADD COLUMN publication_mgmt_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE apps ADD COLUMN visibility TEXT NOT NULL DEFAULT 'unmanaged' CHECK (visibility IN ('protected', 'public', 'unmanaged'));
ALTER TABLE apps ADD COLUMN pinned_commit TEXT NOT NULL DEFAULT '';

CREATE TABLE app_env_vars (
  id           TEXT PRIMARY KEY,
  org_id       TEXT NOT NULL REFERENCES orgs(id),
  app_id       TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  name         TEXT NOT NULL
    CHECK (length(name) BETWEEN 1 AND 128
           AND name GLOB '[A-Za-z_]*'
           AND name NOT GLOB '*[^A-Za-z0-9_]*'),
  is_secret    INTEGER NOT NULL DEFAULT 0,
  required     INTEGER NOT NULL DEFAULT 0,
  source       TEXT NOT NULL CHECK (source IN ('declared', 'manual')),
  state        TEXT NOT NULL CHECK (state IN ('declared', 'set', 'unused')),
  value_sealed BLOB,
  value_hash   TEXT NOT NULL DEFAULT '',
  applied_hash TEXT NOT NULL DEFAULT '',
  updated_by   TEXT REFERENCES users(id),
  updated_at   TEXT NOT NULL,
  UNIQUE (app_id, name)
);

CREATE TABLE app_access_grants (
  org_id     TEXT NOT NULL REFERENCES orgs(id),
  app_id     TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  email      TEXT NOT NULL CHECK (email = lower(email)),
  granted_by TEXT REFERENCES users(id),
  created_at TEXT NOT NULL,
  PRIMARY KEY (app_id, email)
);

CREATE TABLE repo_pushes (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL REFERENCES orgs(id),
  app_id           TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  delivery_id      TEXT NOT NULL,
  received_at      TEXT NOT NULL,
  ref              TEXT NOT NULL,
  branch           TEXT NOT NULL,
  published_branch INTEGER NOT NULL DEFAULT 0,
  pusher_login     TEXT NOT NULL DEFAULT '',
  pusher_user_id   TEXT REFERENCES users(id),
  origin           TEXT NOT NULL CHECK (origin IN ('editor', 'external')),
  author_name      TEXT NOT NULL DEFAULT '',
  author_email     TEXT NOT NULL DEFAULT '',
  commit_count     INTEGER NOT NULL DEFAULT 0,
  head_sha         TEXT NOT NULL DEFAULT '',
  head_message     TEXT NOT NULL DEFAULT '',
  publication_id   TEXT,
  UNIQUE (app_id, delivery_id)
);
CREATE INDEX repo_pushes_app ON repo_pushes(app_id, received_at);

CREATE TABLE publications (
  id             TEXT PRIMARY KEY,
  org_id         TEXT NOT NULL REFERENCES orgs(id),
  app_id         TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  source         TEXT NOT NULL CHECK (source IN ('push', 'manual', 'env_apply', 'restart', 'rollback', 'unpin', 'retry')),
  push_id        TEXT REFERENCES repo_pushes(id) ON DELETE SET NULL,
  commit_sha     TEXT NOT NULL DEFAULT '',
  commit_message TEXT NOT NULL DEFAULT '',
  state          TEXT NOT NULL CHECK (state IN ('queued', 'running', 'success', 'failed', 'cancelled')),
  stage          TEXT NOT NULL DEFAULT 'queued'
    CHECK (stage IN ('queued', 'fetching', 'building', 'starting', 'verifying', 'live', 'failed')),
  failed_stage   TEXT NOT NULL DEFAULT '',
  remote_ref     TEXT NOT NULL DEFAULT '',
  active         INTEGER NOT NULL DEFAULT 0,
  started_at     TEXT NOT NULL,
  finished_at    TEXT,
  stage_log      TEXT NOT NULL DEFAULT '[]',
  log_tail       TEXT NOT NULL DEFAULT '',
  log_truncated  INTEGER NOT NULL DEFAULT 0,
  created_by     TEXT REFERENCES users(id)
);
CREATE INDEX publications_app ON publications(app_id, started_at DESC);
CREATE UNIQUE INDEX publications_one_running ON publications(app_id) WHERE state IN ('queued', 'running');
CREATE UNIQUE INDEX publications_one_active ON publications(app_id) WHERE active = 1;

-- Novos tipos de alerta: o CHECK de kind não muda com ALTER, então a tabela é recriada.
CREATE TABLE alerts_new (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES orgs(id),
  kind        TEXT NOT NULL CHECK (kind IN (
                'ai_key_invalid', 'publication_failed', 'secret_exposed',
                'capacity_full', 'provider_error', 'disk_limit',
                'env_missing', 'drift', 'app_login_unavailable')),
  app_id      TEXT REFERENCES apps(id) ON DELETE CASCADE,
  severity    TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low', 'medium', 'high')),
  message_key TEXT NOT NULL,
  params      TEXT NOT NULL DEFAULT '{}',
  created_at  TEXT NOT NULL,
  read_at     TEXT,
  read_by     TEXT REFERENCES users(id)
);
INSERT INTO alerts_new (id, org_id, kind, app_id, severity, message_key, params, created_at, read_at, read_by)
  SELECT id, org_id, kind, app_id, severity, message_key, params, created_at, read_at, read_by FROM alerts;
DROP TABLE alerts;
ALTER TABLE alerts_new RENAME TO alerts;
CREATE INDEX alerts_unread ON alerts(org_id) WHERE read_at IS NULL;
