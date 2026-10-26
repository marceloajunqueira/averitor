-- Limites próprios de um app: memória e disco que se sobrepõem aos da Receita (0 = segue a Receita e os padrões da instalação).
-- Só acrescenta colunas com padrão 0, então os apps existentes seguem exatamente como estavam.
ALTER TABLE apps ADD COLUMN memory_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_mb >= 0);
ALTER TABLE apps ADD COLUMN disk_mb INTEGER NOT NULL DEFAULT 0 CHECK (disk_mb >= 0);
