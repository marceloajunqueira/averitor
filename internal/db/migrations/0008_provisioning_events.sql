-- Registro detalhado de cada execução de provisionamento (o que cada etapa fez e as chamadas aos provedores).

CREATE TABLE provisioning_events (
  id      TEXT PRIMARY KEY,
  run_id  TEXT NOT NULL REFERENCES provisioning_runs(id) ON DELETE CASCADE,
  at      TEXT NOT NULL,
  level   TEXT NOT NULL CHECK (level IN ('debug', 'info', 'warn', 'error')),
  step    TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL
);

CREATE INDEX provisioning_events_run ON provisioning_events(run_id);
