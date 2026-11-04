-- Backup do próprio Averitor (central): as conexões de backup externo da plataforma (Google Drive, S3), no mesmo formato da tabela
-- connections dos tenants. As configurações (prazo, hora e destino) ficam em platform_settings, chave instance_backup.
CREATE TABLE connections (
  id               TEXT PRIMARY KEY,
  org_id           TEXT NOT NULL,
  kind             TEXT NOT NULL CHECK (kind IN ('backup')),
  provider         TEXT NOT NULL CHECK (provider IN ('gdrive', 's3')),
  name             TEXT NOT NULL,
  config           TEXT NOT NULL DEFAULT '{}',
  credentials_enc  BLOB,
  last_tested_at   TEXT,
  last_test_ok     INTEGER,
  UNIQUE (org_id, name)
);
