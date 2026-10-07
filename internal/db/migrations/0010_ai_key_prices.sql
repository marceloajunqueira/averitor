-- Custo do modelo (dólares por 1 milhão de tokens) e prompt cache, usados no arquivo de importação do Zoo Code.
ALTER TABLE ai_keys ADD COLUMN input_price REAL NOT NULL DEFAULT 0;
ALTER TABLE ai_keys ADD COLUMN output_price REAL NOT NULL DEFAULT 0;
ALTER TABLE ai_keys ADD COLUMN cache_reads_price REAL NOT NULL DEFAULT 0;
ALTER TABLE ai_keys ADD COLUMN cache_writes_price REAL NOT NULL DEFAULT 0;
ALTER TABLE ai_keys ADD COLUMN supports_prompt_cache INTEGER NOT NULL DEFAULT 0;
