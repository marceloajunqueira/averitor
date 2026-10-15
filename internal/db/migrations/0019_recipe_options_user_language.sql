-- Opções de instruções da Receita (JSON nome -> valor), identidade visual da empresa nos apps criados pela Receita e idioma
-- preferido de cada pessoa. Vazios valem os padrões; as versões já gravadas não mudam.
ALTER TABLE recipe_versions ADD COLUMN prompt_options TEXT NOT NULL DEFAULT '{}';
ALTER TABLE recipe_versions ADD COLUMN visual_identity INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN language TEXT NOT NULL DEFAULT '';
