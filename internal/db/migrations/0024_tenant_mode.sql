-- Modo multi-tenant (spec 004): sessão de suporte, sessão restrita do convite, auditoria de suporte, parada por limite
-- rígido e novos alertas. O CHECK de kind em alerts não muda com ALTER, então a tabela é recriada, como na 0017.

ALTER TABLE users ADD COLUMN kind TEXT NOT NULL DEFAULT 'person' CHECK (kind IN ('person', 'support'));
ALTER TABLE users ADD COLUMN support_email TEXT;

ALTER TABLE sessions ADD COLUMN scope TEXT NOT NULL DEFAULT 'full' CHECK (scope IN ('full', 'bootstrap'));
ALTER TABLE sessions ADD COLUMN support_session_id TEXT;

ALTER TABLE audit_log ADD COLUMN via_support INTEGER NOT NULL DEFAULT 0;
ALTER TABLE audit_log ADD COLUMN support_email TEXT NOT NULL DEFAULT '';

ALTER TABLE workspaces ADD COLUMN stop_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE workspaces ADD COLUMN stopped_at TEXT;

CREATE TABLE alerts_new (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES orgs(id),
  kind        TEXT NOT NULL CHECK (kind IN (
                'ai_key_invalid', 'publication_failed', 'secret_exposed',
                'capacity_full', 'provider_error', 'disk_limit',
                'env_missing', 'drift', 'app_login_unavailable',
                'agent_incompatible', 'agent_start_failed', 'backup_failed',
                'tenant_limit_80', 'tenant_limit_100', 'workspace_hard_limit',
                'ai_cap', 'ai_platform_quota', 'legacy_ai_key', 'tenant_suspended')),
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
