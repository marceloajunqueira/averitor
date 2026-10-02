-- Chaves de implantação de cada app: a de leitura vai para o destino de publicação e a de escrita
-- para o ambiente de edição. A parte privada é gravada criptografada.

CREATE TABLE app_keys (
  app_id      TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  kind        TEXT NOT NULL CHECK (kind IN ('read', 'write')),
  public_key  TEXT NOT NULL,
  private_enc BLOB NOT NULL,
  created_at  TEXT NOT NULL,
  PRIMARY KEY (app_id, kind)
);
