-- Alertas dos agentes de conversa (spec 003): chave de IA incompatível e falha ao iniciar o ambiente.
-- O CHECK de kind não muda com ALTER, então a tabela é recriada, como na 0011.
CREATE TABLE alerts_new (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES orgs(id),
  kind        TEXT NOT NULL CHECK (kind IN (
                'ai_key_invalid', 'publication_failed', 'secret_exposed',
                'capacity_full', 'provider_error', 'disk_limit',
                'env_missing', 'drift', 'app_login_unavailable',
                'agent_incompatible', 'agent_start_failed')),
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
