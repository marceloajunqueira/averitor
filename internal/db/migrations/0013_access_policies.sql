-- migrate:foreign-keys-off
-- Políticas de acesso por app (áreas, e-mails ou público) e provedor de acesso (Cloudflare Zero Trust).
-- A tabela connections passa a aceitar o tipo 'access' e o provedor 'cloudflare'; o SQLite não altera CHECK, então ela é
-- recriada (procedimento oficial: chaves estrangeiras desligadas durante a troca e conferidas antes do commit).
CREATE TABLE connections_new (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL REFERENCES orgs(id),
  kind             TEXT NOT NULL CHECK (kind IN ('repo', 'publisher', 'identity', 'access')),
  provider         TEXT NOT NULL CHECK (provider IN ('gitea', 'github', 'coolify', 'oidc', 'cloudflare')),
  name             TEXT NOT NULL,
  config           TEXT NOT NULL DEFAULT '{}',
  credentials_enc  BLOB,
  last_tested_at   TEXT,
  last_test_ok     INTEGER,
  UNIQUE (org_id, name)
);
INSERT INTO connections_new (id, org_id, kind, provider, name, config, credentials_enc, last_tested_at, last_test_ok)
  SELECT id, org_id, kind, provider, name, config, credentials_enc, last_tested_at, last_test_ok FROM connections;
DROP TABLE connections;
ALTER TABLE connections_new RENAME TO connections;

-- 'areas': administradores e membros das áreas escolhidas (sem escolha, a área do app); 'emails': administradores e as
-- pessoas de app_access_grants. O modo público continua em apps.visibility = 'public'.
ALTER TABLE apps ADD COLUMN access_mode TEXT NOT NULL DEFAULT 'areas' CHECK (access_mode IN ('areas', 'emails'));

CREATE TABLE app_access_areas (
  app_id  TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  area_id TEXT NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
  PRIMARY KEY (app_id, area_id)
);

-- Estado da última sincronização da política com o provedor de acesso; remote_* guardam o que foi criado lá.
CREATE TABLE app_access_sync (
  app_id           TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
  provider         TEXT NOT NULL,
  host             TEXT NOT NULL DEFAULT '',
  remote_app_id    TEXT NOT NULL DEFAULT '',
  remote_policy_id TEXT NOT NULL DEFAULT '',
  hash             TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL CHECK (state IN ('synced', 'pending', 'error')),
  error            TEXT NOT NULL DEFAULT '',
  synced_at        TEXT
);
