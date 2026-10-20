-- Convites do primeiro acesso de um tenant (spec 004): o token nunca é guardado, só o hash.

CREATE TABLE tenant_invites (
  id          TEXT PRIMARY KEY,
  tenant_id   TEXT NOT NULL REFERENCES tenants(id),
  email       TEXT NOT NULL CHECK (email = lower(email)),
  token_hash  TEXT NOT NULL UNIQUE,
  expires_at  TEXT NOT NULL,
  used_at     TEXT,
  revoked_at  TEXT,
  created_by  TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE INDEX tenant_invites_tenant ON tenant_invites(tenant_id);

-- Sessões do primeiro acesso (escopo bootstrap): só alcançam o cadastro do login do tenant.
CREATE TABLE tenant_bootstrap_sessions (
  id         TEXT PRIMARY KEY,
  tenant_id  TEXT NOT NULL REFERENCES tenants(id),
  invite_id  TEXT NOT NULL REFERENCES tenant_invites(id),
  email      TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX tenant_bootstrap_sessions_tenant ON tenant_bootstrap_sessions(tenant_id);

-- Suspensão: o bloqueio é imediato (estado), a parada dos apps no destino é repetida até confirmar.
ALTER TABLE tenants ADD COLUMN apps_stopped INTEGER NOT NULL DEFAULT 0;
