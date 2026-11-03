-- migrate:foreign-keys-off
-- Backup externo: a tabela connections passa a aceitar o tipo 'backup' e o provedor 'gdrive' (Google Drive). O SQLite não
-- altera CHECK, então ela é recriada como na 0013. As configurações novas (backupStorage, backupConnectionId) ficam no JSON de org_settings.
CREATE TABLE connections_new (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL REFERENCES orgs(id),
  kind             TEXT NOT NULL CHECK (kind IN ('repo', 'publisher', 'identity', 'access', 'backup')),
  provider         TEXT NOT NULL CHECK (provider IN ('gitea', 'github', 'coolify', 'oidc', 'cloudflare', 'gdrive')),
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
