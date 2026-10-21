-- Sessões de suporte (spec 004): um super admin entra no portal de um tenant com um ticket de uso único (só o hash é guardado).
-- A sessão vence por inatividade e por tempo total (platform_settings), e cada uma fica registrada com o motivo.

CREATE TABLE support_sessions (
  id                TEXT PRIMARY KEY,
  tenant_id         TEXT NOT NULL REFERENCES tenants(id),
  super_admin_email TEXT NOT NULL,
  reason            TEXT NOT NULL DEFAULT '',
  started_at        TEXT NOT NULL,
  last_seen_at      TEXT NOT NULL,
  expires_at        TEXT NOT NULL,
  ended_at          TEXT,
  ended_by          TEXT NOT NULL DEFAULT '',
  ticket_hash       TEXT NOT NULL UNIQUE,
  ticket_expires_at TEXT NOT NULL,
  ticket_used_at    TEXT
);
CREATE INDEX support_sessions_tenant ON support_sessions(tenant_id);
