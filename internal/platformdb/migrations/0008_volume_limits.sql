-- Spec 007: limite de volumes dos apps publicados por tenant e pasta do tenant nos destinos de backup. Migração aditiva.

-- Exceção do limite de volumes por app (bytes) do tenant; NULL = vale o padrão global.
ALTER TABLE tenants ADD COLUMN volume_limit_bytes INTEGER;

-- Nome da pasta do tenant nos destinos de backup externos (slug no primeiro uso; não muda ao renomear o slug em S3/pasta).
ALTER TABLE tenants ADD COLUMN backup_folder TEXT;
