-- Blocos de instruções da Receita (stack, perfil do público e fluxo de publicação). Vazios, a versão usa só o agents_md,
-- como antes; as versões já gravadas não mudam.
ALTER TABLE recipe_versions ADD COLUMN stack TEXT NOT NULL DEFAULT '';
ALTER TABLE recipe_versions ADD COLUMN prompt_profile TEXT NOT NULL DEFAULT '';
ALTER TABLE recipe_versions ADD COLUMN prompt_workflow TEXT NOT NULL DEFAULT '';
