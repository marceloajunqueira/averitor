-- Prévia do app a partir do ambiente (spec 003): a Receita diz em que porta o app responde. O comando de início
-- (start_command, que já existia sem uso) passa a ser o comando que o Averitor executa para iniciar o app.
ALTER TABLE recipe_versions ADD COLUMN preview_port INTEGER NOT NULL DEFAULT 0;

-- Só as versões da Receita padrão que ainda não têm comando; Receitas personalizadas não são tocadas.
UPDATE recipe_versions
SET start_command = 'streamlit run app.py --server.port={{preview.port}} --server.address=0.0.0.0 --server.headless=true',
    preview_port = 8501
WHERE start_command = ''
  AND recipe_id IN (SELECT id FROM recipes WHERE name = 'Padrão');
