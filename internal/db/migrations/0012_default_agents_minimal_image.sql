-- A imagem do ambiente ficou mínima (sem Node.js nem compiladores) e instala o requirements.txt do app ao ligar.
-- Atualiza a orientação da IA na Receita padrão. Só troca o parágrafo original, intacto: Receitas editadas pelo admin
-- não são tocadas.
UPDATE recipe_versions
SET agents_md = replace(agents_md, '- Python 3, pip, Node.js e npm já estão instalados. Instale as dependências com `pip install -r requirements.txt` (vão
  para a sua pasta e continuam nas próximas vezes) e **nunca** baixe nem compile o Python ou o Node por conta própria.',
  '- Python 3 e pip já estão instalados (não há Node.js nem compiladores: prefira bibliotecas Python que tenham pacote pronto).
  Liste as dependências do app no `requirements.txt`: o ambiente as instala sozinho ao ligar, em segundo plano, e só de novo
  quando o arquivo muda. Para saber como está, leia `~/.craftero/deps.status` (`installing`, `done` ou `failed`) e, se falhou,
  `~/.craftero/deps.log`. Depois de editar o `requirements.txt`, instale na hora com `pip install -r requirements.txt`.
  **Nunca** baixe nem compile o Python por conta própria.')
WHERE agents_md LIKE '%Node.js e npm já estão instalados%';
