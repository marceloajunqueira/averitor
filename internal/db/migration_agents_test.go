package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A 0012 troca só o parágrafo original do AGENTS.md da Receita padrão e não mexe em uma Receita editada.
func TestDefaultAgentsMigrationReplacesOnlyTheOriginalParagraph(t *testing.T) {
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "legacy.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)

	files, _ := filepath.Glob("migrations/*.sql")
	sort.Strings(files)
	var last string
	for _, f := range files {
		if strings.HasSuffix(f, "0012_default_agents_minimal_image.sql") {
			last = f
			break
		}
		body, _ := os.ReadFile(f)
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if last == "" {
		t.Fatal("migração 0012 não encontrada")
	}
	original := "# Regras\n\n- Python 3, pip, Node.js e npm já estão instalados. Instale as dependências com `pip install -r requirements.txt` (vão\n  para a sua pasta e continuam nas próximas vezes) e **nunca** baixe nem compile o Python ou o Node por conta própria.\n- Outra regra.\n"
	edited := "# Minhas regras\n\nNode.js e npm já estão instalados, use à vontade.\n"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{}')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c2', 'o1', 'publisher', 'coolify', 'p', '{}')`, nil},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('r1', 'o1', 'R', 'x')`, nil},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md, created_at) VALUES ('v1', 'r1', 1, 'c1', 'c2', ?, 'x')`, []any{original}},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md, created_at) VALUES ('v2', 'r1', 2, 'c1', 'c2', ?, 'x')`, []any{edited}},
	} {
		if _, err := raw.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	body, _ := os.ReadFile(last)
	if _, err := raw.Exec(string(body)); err != nil {
		t.Fatalf("0012: %v", err)
	}
	var v1, v2 string
	_ = raw.QueryRow(`SELECT agents_md FROM recipe_versions WHERE id='v1'`).Scan(&v1)
	_ = raw.QueryRow(`SELECT agents_md FROM recipe_versions WHERE id='v2'`).Scan(&v2)
	if strings.Contains(v1, "Node.js e npm já estão instalados") || !strings.Contains(v1, "deps.status") || !strings.HasSuffix(v1, "- Outra regra.\n") {
		t.Fatalf("a Receita intacta deveria ter o parágrafo novo e manter o resto: %s", v1)
	}
	if v2 != edited {
		t.Fatalf("a Receita editada não pode mudar: %s", v2)
	}
}
