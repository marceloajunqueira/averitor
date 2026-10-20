-- Proxy de IA (spec 004, US7): credenciais dos ambientes e eventos de consumo. Só tabelas novas: nada do que já existe muda,
-- então uma instalação que não liga o proxy (AI_PROXY) segue idêntica e apenas ganha duas tabelas vazias.

-- A credencial que o ambiente recebe no lugar da chave real. O servidor guarda só o hash SHA-256 do token.
CREATE TABLE ai_credentials (
  token_hash   TEXT PRIMARY KEY,
  app_id       TEXT NOT NULL,
  workspace_id TEXT NOT NULL,
  ai_key_id    TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  revoked_at   TEXT
);
CREATE INDEX ai_credentials_workspace ON ai_credentials(workspace_id);

-- Uma linha por chamada ao modelo. Sem chaves estrangeiras de propósito: o histórico de consumo sobrevive à exclusão do app,
-- da pessoa ou da chave (o relatório mostra o que foi removido como tal).
CREATE TABLE ai_usage_events (
  id            TEXT PRIMARY KEY,
  at            TEXT NOT NULL,
  app_id        TEXT NOT NULL,
  user_id       TEXT,
  ai_key_id     TEXT NOT NULL,
  model         TEXT NOT NULL DEFAULT '',
  path          TEXT NOT NULL DEFAULT '',
  tokens_in     INTEGER NOT NULL DEFAULT 0,
  tokens_out    INTEGER NOT NULL DEFAULT 0,
  tokens_cached INTEGER NOT NULL DEFAULT 0,
  cost_micros   INTEGER NOT NULL DEFAULT 0,
  estimated     INTEGER NOT NULL DEFAULT 0 CHECK (estimated IN (0, 1)),
  streamed      INTEGER NOT NULL DEFAULT 0 CHECK (streamed IN (0, 1)),
  status        INTEGER NOT NULL DEFAULT 0,
  latency_ms    INTEGER NOT NULL DEFAULT 0,
  error         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX ai_usage_at ON ai_usage_events(at);
CREATE INDEX ai_usage_app_at ON ai_usage_events(app_id, at);
