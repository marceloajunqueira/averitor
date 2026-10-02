-- O compose.yaml da Receita padrão publicava a porta 8501 no servidor ("ports"), e o segundo app a criar falhava com
-- "port is already allocated". O destino de publicação já roteia pela porta exposta, então basta "expose".
-- Só troca o texto original, intacto: Receitas editadas pelo admin não são tocadas.
UPDATE recipe_versions
SET initial_files = replace(initial_files, 'services:\n  app:\n    build: .\n    ports:\n      - \"8501:8501\"\n    restart: unless-stopped\n', 'services:\n  app:\n    build: .\n    expose:\n      - \"8501\"\n    restart: unless-stopped\n')
WHERE initial_files LIKE '%8501:8501%';
