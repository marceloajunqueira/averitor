-- Central de administração (spec 004): super admins, sessões da central e o provedor de login da central.

CREATE TABLE super_admins (
  email        TEXT PRIMARY KEY CHECK (email = lower(email)),
  display_name TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL CHECK (source IN ('env', 'registered')),
  created_by   TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  disabled_at  TEXT
);

CREATE TABLE central_sessions (
  id         TEXT PRIMARY KEY,
  email      TEXT NOT NULL REFERENCES super_admins(email) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX central_sessions_email ON central_sessions(email);

-- No máximo um provedor de login da central; o segredo fica cifrado com a chave da plataforma.
CREATE TABLE central_login (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  kind       TEXT NOT NULL DEFAULT 'oidc',
  config     TEXT NOT NULL DEFAULT '{}',
  secret_enc BLOB,
  enabled    INTEGER NOT NULL DEFAULT 0
);
