-- A opção de documentação "readme" virou "completa": o README.md passou a ser sempre obrigatório (núcleo das instruções).
UPDATE recipe_versions
SET prompt_options = replace(prompt_options, '"docs":"readme"', '"docs":"completa"')
WHERE prompt_options LIKE '%"docs":"readme"%';
