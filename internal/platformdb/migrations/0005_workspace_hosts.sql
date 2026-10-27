-- Hosts de ambientes (spec 005): servidores com Docker onde os ambientes de edição rodam, a colocação de cada ambiente num
-- host, as regras por tenant e os movimentos de ambientes entre hosts. Só aditiva: uma versão anterior ignora estas tabelas.

CREATE TABLE workspace_hosts (
  id                TEXT PRIMARY KEY,
  kind              TEXT NOT NULL CHECK (kind IN ('local', 'remote')),
  name              TEXT NOT NULL UNIQUE,
  address           TEXT NOT NULL DEFAULT '',
  secret_enc        BLOB,
  state             TEXT NOT NULL DEFAULT 'disabled' CHECK (state IN ('available', 'disabled', 'draining', 'lost')),
  mem_limit_pct     INTEGER NOT NULL DEFAULT 90 CHECK (mem_limit_pct BETWEEN 50 AND 99),
  disk_limit_pct    INTEGER NOT NULL DEFAULT 90 CHECK (disk_limit_pct BETWEEN 50 AND 99),
  lost_reason       TEXT NOT NULL DEFAULT '',
  lost_at           TEXT,
  unreachable_since TEXT,
  fail_count        INTEGER NOT NULL DEFAULT 0,
  last_error        TEXT NOT NULL DEFAULT '',
  agent_version     TEXT NOT NULL DEFAULT '',
  api_version       INTEGER NOT NULL DEFAULT 0,
  docker_version    TEXT NOT NULL DEFAULT '',
  docker_id         TEXT NOT NULL DEFAULT '',
  arch              TEXT NOT NULL DEFAULT '',
  mem_total         INTEGER NOT NULL DEFAULT 0,
  mem_available     INTEGER NOT NULL DEFAULT 0,
  disk_total        INTEGER NOT NULL DEFAULT 0,
  disk_free         INTEGER NOT NULL DEFAULT 0,
  env_mem_used      INTEGER NOT NULL DEFAULT 0,
  image_ref         TEXT NOT NULL DEFAULT '',
  image_digest      TEXT NOT NULL DEFAULT '',
  checked_at        TEXT,
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL
);

CREATE TABLE host_placements (
  tenant_id     TEXT NOT NULL,
  app_id        TEXT NOT NULL,
  host_id       TEXT NOT NULL REFERENCES workspace_hosts(id),
  mem_bytes     INTEGER NOT NULL DEFAULT 0,
  disk_bytes    INTEGER NOT NULL DEFAULT 0,
  running       INTEGER NOT NULL DEFAULT 0,
  pending_since TEXT,
  state         TEXT NOT NULL DEFAULT 'placed' CHECK (state IN ('placed', 'moving', 'lost')),
  placed_at     TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (tenant_id, app_id)
);
CREATE UNIQUE INDEX host_placements_app ON host_placements(app_id);
CREATE INDEX host_placements_host ON host_placements(host_id);

CREATE TABLE host_tenant_rules (
  tenant_id TEXT NOT NULL,
  host_id   TEXT NOT NULL REFERENCES workspace_hosts(id),
  mode      TEXT NOT NULL CHECK (mode IN ('allow', 'exclusive')),
  PRIMARY KEY (tenant_id, host_id, mode)
);
CREATE INDEX host_tenant_rules_host ON host_tenant_rules(host_id);

CREATE TABLE host_moves (
  id           TEXT PRIMARY KEY,
  tenant_id    TEXT NOT NULL,
  app_id       TEXT NOT NULL,
  from_host    TEXT NOT NULL REFERENCES workspace_hosts(id),
  to_host      TEXT NOT NULL REFERENCES workspace_hosts(id),
  state        TEXT NOT NULL CHECK (state IN ('copying', 'verifying', 'awaiting_cleanup', 'done', 'failed', 'canceled')),
  files        INTEGER NOT NULL DEFAULT 0,
  bytes        INTEGER NOT NULL DEFAULT 0,
  copied_bytes INTEGER NOT NULL DEFAULT 0,
  sha256       TEXT NOT NULL DEFAULT '',
  actor_id     TEXT NOT NULL DEFAULT '',
  error        TEXT NOT NULL DEFAULT '',
  started_at   TEXT NOT NULL,
  finished_at  TEXT
);
CREATE UNIQUE INDEX host_moves_active ON host_moves(app_id) WHERE state IN ('copying', 'verifying');

-- platform_alerts passa a aceitar os alertas de host (o CHECK de kind não pode ser alterado: copia a tabela).
CREATE TABLE platform_alerts_new (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL CHECK (kind IN (
                'server_capacity', 'limits_overcommit', 'tenant_over_limit', 'migration_failed',
                'ai_platform_quota', 'ai_proxy_down', 'job_failing', 'legacy_ai_keys',
                'host_unavailable', 'host_capacity', 'host_no_capacity', 'host_image', 'host_incompatible')),
  tenant_id   TEXT,
  severity    TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low', 'medium', 'high')),
  message_key TEXT NOT NULL,
  params      TEXT NOT NULL DEFAULT '{}',
  created_at  TEXT NOT NULL,
  read_at     TEXT
);
INSERT INTO platform_alerts_new SELECT id, kind, tenant_id, severity, message_key, params, created_at, read_at FROM platform_alerts;
DROP TABLE platform_alerts;
ALTER TABLE platform_alerts_new RENAME TO platform_alerts;
CREATE INDEX platform_alerts_created ON platform_alerts(created_at);
