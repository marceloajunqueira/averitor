-- Token OAuth que cada pessoa recebe ao entrar pelo Gitea (quando a conexão de login tem gitAccess ligado): o ambiente de
-- edição o usa no git por HTTPS, para que o envio de alterações seja feito pela própria pessoa. Cifrado em repouso.
CREATE TABLE user_git_tokens (
  user_id       TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL,
  access_enc    BLOB NOT NULL,
  refresh_enc   BLOB,
  expires_at    TEXT,
  updated_at    TEXT NOT NULL
);
