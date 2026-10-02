-- Chaves de IA cadastradas (uma por modelo/endereço) e escolha da chave em cada app.
-- Migra a chave única que ficava nas configurações e o sufixo de domínio, que passa a ser da conexão de publicação.

CREATE TABLE ai_keys (
  id              TEXT PRIMARY KEY,
  org_id          TEXT NOT NULL REFERENCES orgs(id),
  name            TEXT NOT NULL,
  base_url        TEXT NOT NULL,
  model           TEXT NOT NULL DEFAULT '',
  context_window  INTEGER NOT NULL DEFAULT 128000,
  supports_images INTEGER NOT NULL DEFAULT 0,
  api_key_enc     BLOB NOT NULL,
  created_at      TEXT NOT NULL,
  UNIQUE (org_id, name)
);

ALTER TABLE apps ADD COLUMN ai_key_id TEXT REFERENCES ai_keys(id);
CREATE INDEX apps_ai_key ON apps(ai_key_id);

INSERT INTO ai_keys (id, org_id, name, base_url, model, context_window, supports_images, api_key_enc, created_at)
SELECT lower(hex(randomblob(16))), g.org_id, 'Chave padrão',
       json_extract(CAST(g.value AS TEXT), '$.ai.baseUrl'),
       COALESCE(json_extract(CAST(g.value AS TEXT), '$.ai.model'), ''),
       COALESCE(json_extract(CAST(g.value AS TEXT), '$.ai.contextWindow'), 128000),
       COALESCE(json_extract(CAST(g.value AS TEXT), '$.ai.supportsImages'), 0),
       k.value,
       strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM org_settings g
JOIN org_settings k ON k.org_id = g.org_id AND k.key = 'ai_api_key'
WHERE g.key = 'general'
  AND COALESCE(json_extract(CAST(g.value AS TEXT), '$.ai.baseUrl'), '') <> '';

UPDATE apps SET ai_key_id = (SELECT id FROM ai_keys WHERE ai_keys.org_id = apps.org_id LIMIT 1);

DELETE FROM org_settings WHERE key = 'ai_api_key';

UPDATE connections
SET config = json_set(config, '$.domainSuffix',
      (SELECT json_extract(CAST(s.value AS TEXT), '$.domainSuffix') FROM org_settings s
        WHERE s.org_id = connections.org_id AND s.key = 'general'))
WHERE kind = 'publisher'
  AND COALESCE((SELECT json_extract(CAST(s.value AS TEXT), '$.domainSuffix') FROM org_settings s
                 WHERE s.org_id = connections.org_id AND s.key = 'general'), '') <> '';
