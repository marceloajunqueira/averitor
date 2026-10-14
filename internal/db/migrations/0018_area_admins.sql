-- Admin de área: quem administra os apps da própria área. Chaves de IA ligadas a áreas: o admin de área só vê e usa as da sua.
ALTER TABLE area_members ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0;

CREATE TABLE ai_key_areas (
  ai_key_id TEXT NOT NULL REFERENCES ai_keys(id) ON DELETE CASCADE,
  area_id   TEXT NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
  PRIMARY KEY (ai_key_id, area_id)
);
CREATE INDEX idx_ai_key_areas_area ON ai_key_areas(area_id);
