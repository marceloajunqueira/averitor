-- A imagem do ambiente passa a ser opcional na Receita: vazio segue a imagem padrão da instalação.
-- Versões que só tinham o valor padrão antigo deixam de congelá-lo.
UPDATE recipe_versions SET image = '' WHERE image = 'craftero-workspace';
