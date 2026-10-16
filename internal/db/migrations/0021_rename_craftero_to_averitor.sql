-- Renomeação Craftero -> Averitor: ajusta valores já gravados que apontavam para os nomes antigos.
UPDATE apps SET image = replace(image, 'craftero-workspace', 'averitor-workspace')
WHERE image LIKE '%craftero-workspace%';

UPDATE recipe_versions SET image = replace(image, 'craftero-workspace', 'averitor-workspace')
WHERE image LIKE '%craftero-workspace%';

UPDATE recipe_versions SET agents_md = replace(agents_md, '~/.craftero/', '~/.averitor/')
WHERE agents_md LIKE '%~/.craftero/%';
