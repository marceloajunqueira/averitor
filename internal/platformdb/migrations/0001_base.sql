-- Base da plataforma (spec 004): instalação, configuração, tenants, hosts, auditoria, alertas e estado das tarefas.

CREATE TABLE install_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE platform_settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE tenants (
  id                   TEXT PRIMARY KEY,
  slug                 TEXT NOT NULL UNIQUE,
  name                 TEXT NOT NULL,
  state                TEXT NOT NULL CHECK (state IN ('provisioning', 'active', 'suspended', 'removing', 'migration_failed', 'removed')),
  company              TEXT NOT NULL DEFAULT '{}',
  plan_id              TEXT,
  legacy_keys          INTEGER NOT NULL DEFAULT 0,
  legacy_sessions      INTEGER NOT NULL DEFAULT 0,
  schema_version       TEXT NOT NULL DEFAULT '',
  suspend_reason       TEXT NOT NULL DEFAULT '',
  suspended_at         TEXT,
  removal_requested_at TEXT,
  removal_due_at       TEXT,
  created_at           TEXT NOT NULL,
  created_by           TEXT NOT NULL DEFAULT ''
);
CREATE INDEX tenants_state ON tenants(state);

CREATE TABLE tenant_hosts (
  host       TEXT PRIMARY KEY,
  tenant_id  TEXT NOT NULL REFERENCES tenants(id),
  kind       TEXT NOT NULL CHECK (kind IN ('primary', 'alias')),
  expires_at TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX tenant_hosts_tenant ON tenant_hosts(tenant_id);
-- um único endereço principal por tenant
CREATE UNIQUE INDEX tenant_hosts_one_primary ON tenant_hosts(tenant_id) WHERE kind = 'primary';

CREATE TABLE slug_reservations (
  slug           TEXT PRIMARY KEY,
  tenant_id      TEXT NOT NULL,
  reserved_until TEXT NOT NULL
);

CREATE TABLE platform_audit (
  id          TEXT PRIMARY KEY,
  ts          TEXT NOT NULL,
  actor_email TEXT NOT NULL DEFAULT '',
  action      TEXT NOT NULL,
  tenant_id   TEXT,
  target_type TEXT NOT NULL DEFAULT '',
  target_id   TEXT NOT NULL DEFAULT '',
  reason      TEXT NOT NULL DEFAULT '',
  details     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX platform_audit_ts ON platform_audit(ts);
CREATE INDEX platform_audit_tenant ON platform_audit(tenant_id, ts);

CREATE TABLE platform_alerts (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL CHECK (kind IN (
                'server_capacity', 'limits_overcommit', 'tenant_over_limit', 'migration_failed',
                'ai_platform_quota', 'ai_proxy_down', 'job_failing', 'legacy_ai_keys')),
  tenant_id   TEXT,
  severity    TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low', 'medium', 'high')),
  message_key TEXT NOT NULL,
  params      TEXT NOT NULL DEFAULT '{}',
  created_at  TEXT NOT NULL,
  read_at     TEXT
);
CREATE INDEX platform_alerts_created ON platform_alerts(created_at);

CREATE TABLE job_runs (
  tenant_id       TEXT NOT NULL,
  job             TEXT NOT NULL,
  last_started_at TEXT NOT NULL,
  last_ok_at      TEXT,
  last_error      TEXT NOT NULL DEFAULT '',
  duration_ms     INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (tenant_id, job)
);
