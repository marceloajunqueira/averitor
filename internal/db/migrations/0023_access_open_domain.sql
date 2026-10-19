-- Modo de acesso "Aberto para o domínio": o CHECK de access_mode não aceita valor novo e o SQLite não o altera, então o
-- modo fica numa coluna própria (1 = qualquer pessoa dos domínios do login dos apps; access_mode segue 'areas').
ALTER TABLE apps ADD COLUMN access_domain INTEGER NOT NULL DEFAULT 0 CHECK (access_domain IN (0, 1));
