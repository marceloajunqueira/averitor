-- migrate:foreign-keys-off
-- Receita sem destino de publicação ("Não publicar"): publisher_connection_id passa a aceitar NULL. O SQLite não remove
-- NOT NULL, então a tabela é recriada (chaves estrangeiras desligadas durante a troca e conferidas antes do commit).
CREATE TABLE recipe_versions_new (
  id                      TEXT PRIMARY KEY,
  recipe_id               TEXT NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
  version                 INTEGER NOT NULL,
  repo_connection_id      TEXT NOT NULL REFERENCES connections(id),
  publisher_connection_id TEXT REFERENCES connections(id),
  agents_md               TEXT NOT NULL DEFAULT '',
  initial_files           TEXT NOT NULL DEFAULT '[]',
  editor_config           TEXT NOT NULL DEFAULT '{}',
  approval_policy         TEXT NOT NULL DEFAULT 'safe' CHECK (approval_policy IN ('safe', 'full')),
  approval_lists          TEXT NOT NULL DEFAULT '{}',
  resources               TEXT NOT NULL DEFAULT '{}',
  image                   TEXT NOT NULL DEFAULT 'averitor-workspace',
  start_command           TEXT NOT NULL DEFAULT '',
  created_at              TEXT NOT NULL,
  preview_port            INTEGER NOT NULL DEFAULT 0,
  stack                   TEXT NOT NULL DEFAULT '',
  prompt_profile          TEXT NOT NULL DEFAULT '',
  prompt_workflow         TEXT NOT NULL DEFAULT '',
  prompt_options          TEXT NOT NULL DEFAULT '{}',
  visual_identity         INTEGER NOT NULL DEFAULT 0,
  UNIQUE (recipe_id, version)
);
INSERT INTO recipe_versions_new (id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md,
    initial_files, editor_config, approval_policy, approval_lists, resources, image, start_command, created_at,
    preview_port, stack, prompt_profile, prompt_workflow, prompt_options, visual_identity)
  SELECT id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md,
    initial_files, editor_config, approval_policy, approval_lists, resources, image, start_command, created_at,
    preview_port, stack, prompt_profile, prompt_workflow, prompt_options, visual_identity FROM recipe_versions;
DROP TABLE recipe_versions;
ALTER TABLE recipe_versions_new RENAME TO recipe_versions;
