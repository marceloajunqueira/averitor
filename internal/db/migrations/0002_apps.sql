-- Receitas, apps, workspaces, janelas e bloqueios.

CREATE TABLE recipes (
  id         TEXT PRIMARY KEY,
  org_id     TEXT NOT NULL REFERENCES orgs(id),
  name       TEXT NOT NULL,
  archived   INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  UNIQUE (org_id, name)
);

CREATE TABLE recipe_versions (
  id                      TEXT PRIMARY KEY,
  recipe_id               TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
  version                 INTEGER NOT NULL,
  repo_connection_id      TEXT NOT NULL REFERENCES connections(id),
  publisher_connection_id TEXT NOT NULL REFERENCES connections(id),
  agents_md               TEXT NOT NULL DEFAULT '',
  initial_files           TEXT NOT NULL DEFAULT '[]',
  editor_config           TEXT NOT NULL DEFAULT '{}',
  approval_policy         TEXT NOT NULL DEFAULT 'safe' CHECK (approval_policy IN ('safe', 'full')),
  approval_lists          TEXT NOT NULL DEFAULT '{}',
  resources               TEXT NOT NULL DEFAULT '{}',
  image                   TEXT NOT NULL DEFAULT 'craftero-workspace',
  start_command           TEXT NOT NULL DEFAULT '',
  created_at              TEXT NOT NULL,
  UNIQUE (recipe_id, version)
);

CREATE TABLE recipe_areas (
  recipe_id TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
  area_id   TEXT NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
  PRIMARY KEY (recipe_id, area_id)
);

CREATE TABLE apps (
  id                      TEXT PRIMARY KEY,
  org_id                  TEXT NOT NULL REFERENCES orgs(id),
  area_id                 TEXT NOT NULL REFERENCES areas(id),
  folder_id               TEXT REFERENCES folders(id),
  recipe_id               TEXT NOT NULL REFERENCES recipes(id),
  recipe_version_id       TEXT NOT NULL REFERENCES recipe_versions(id),
  name                    TEXT NOT NULL
    CHECK (length(name) BETWEEN 1 AND 63
           AND name GLOB '[a-z0-9]*'
           AND name NOT GLOB '*[^a-z0-9_-]*'),
  repo_ref                TEXT NOT NULL DEFAULT '{}',
  publisher_ref           TEXT NOT NULL DEFAULT '{}',
  public_url              TEXT NOT NULL DEFAULT '',
  terminal_enabled        INTEGER NOT NULL DEFAULT 0,
  last_publication_status TEXT NOT NULL DEFAULT '',
  last_publication_at     TEXT,
  created_by              TEXT REFERENCES users(id),
  created_at              TEXT NOT NULL,
  UNIQUE (org_id, name)
);
CREATE INDEX apps_area ON apps(area_id);

CREATE TABLE workspaces (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL REFERENCES orgs(id),
  app_id           TEXT NOT NULL UNIQUE REFERENCES apps(id) ON DELETE CASCADE,
  container_id     TEXT,
  network_name     TEXT,
  data_path        TEXT NOT NULL,
  state            TEXT NOT NULL CHECK (state IN ('preparing', 'stopped', 'starting', 'running', 'stopping', 'error')),
  image_version    TEXT NOT NULL DEFAULT '',
  ttl_started_at   TEXT,
  last_activity_at TEXT,
  created_at       TEXT NOT NULL
);

CREATE TABLE window_sessions (
  id                 TEXT PRIMARY KEY,
  workspace_id       TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  user_id            TEXT NOT NULL REFERENCES users(id),
  kind               TEXT NOT NULL CHECK (kind IN ('editor', 'terminal')),
  opened_at          TEXT NOT NULL,
  last_heartbeat_at  TEXT NOT NULL,
  last_activity_at   TEXT NOT NULL,
  closed_at          TEXT,
  closed_reason      TEXT CHECK (closed_reason IN ('user', 'disconnect', 'idle', 'takeover', 'stopped', 'revoked'))
);
CREATE INDEX window_sessions_open ON window_sessions(workspace_id) WHERE closed_at IS NULL;

CREATE TABLE workspace_locks (
  workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
  user_id      TEXT NOT NULL REFERENCES users(id),
  acquired_at  TEXT NOT NULL,
  released_at  TEXT,
  grace_until  TEXT
);
