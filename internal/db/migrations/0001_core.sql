-- Núcleo: organização, configurações, usuários, áreas, pastas, conexões e sessões.

CREATE TABLE orgs (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE org_settings (
  org_id TEXT NOT NULL REFERENCES orgs(id),
  key    TEXT NOT NULL,
  value  BLOB NOT NULL,
  PRIMARY KEY (org_id, key)
);

CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  org_id        TEXT NOT NULL REFERENCES orgs(id),
  email         TEXT NOT NULL,
  name          TEXT NOT NULL DEFAULT '',
  role          TEXT NOT NULL CHECK (role IN ('admin', 'user')),
  created_at    TEXT NOT NULL,
  last_login_at TEXT,
  UNIQUE (org_id, email)
);

CREATE TABLE areas (
  id         TEXT PRIMARY KEY,
  org_id     TEXT NOT NULL REFERENCES orgs(id),
  name       TEXT NOT NULL,
  slug       TEXT NOT NULL,
  created_at TEXT NOT NULL,
  UNIQUE (org_id, slug)
);

CREATE TABLE area_members (
  area_id    TEXT NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY (area_id, user_id)
);

CREATE TABLE connections (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL REFERENCES orgs(id),
  kind             TEXT NOT NULL CHECK (kind IN ('repo', 'publisher', 'identity')),
  provider         TEXT NOT NULL CHECK (provider IN ('gitea', 'github', 'coolify', 'oidc')),
  name             TEXT NOT NULL,
  config           TEXT NOT NULL DEFAULT '{}',
  credentials_enc  BLOB,
  last_tested_at   TEXT,
  last_test_ok     INTEGER,
  UNIQUE (org_id, name)
);

CREATE TABLE area_mirrors (
  area_id       TEXT NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL REFERENCES connections(id),
  remote_org    TEXT NOT NULL,
  remote_team_id TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (area_id, connection_id)
);

CREATE TABLE folders (
  id         TEXT PRIMARY KEY,
  org_id     TEXT NOT NULL REFERENCES orgs(id),
  area_id    TEXT NOT NULL REFERENCES areas(id),
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL,
  UNIQUE (area_id, name)
);

CREATE TABLE sessions (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions(user_id);
