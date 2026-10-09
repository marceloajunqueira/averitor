package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A 0014 só preenche comando e porta da Receita padrão que ainda não tem comando; as demais ficam como estão.
func TestPreviewMigrationFillsOnlyTheDefaultRecipe(t *testing.T) {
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
		if strings.HasSuffix(f, "0014_agents_preview.sql") {
			last = f
			break
		}
		body, _ := os.ReadFile(f)
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if last == "" {
		t.Fatal("migração 0014 não encontrada")
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{}')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c2', 'o1', 'publisher', 'coolify', 'p', '{}')`, nil},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('rd', 'o1', 'Padrão', 'x')`, nil},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('rx', 'o1', 'Minha', 'x')`, nil},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES ('d1', 'rd', 1, 'c1', 'c2', 'x')`, nil},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, start_command, created_at) VALUES ('d2', 'rd', 2, 'c1', 'c2', 'meu comando', 'x')`, nil},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES ('x1', 'rx', 1, 'c1', 'c2', 'x')`, nil},
	} {
		if _, err := raw.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	body, _ := os.ReadFile(last)
	if _, err := raw.Exec(string(body)); err != nil {
		t.Fatalf("0014: %v", err)
	}
	get := func(id string) (cmd string, port int) {
		if err := raw.QueryRow(`SELECT start_command, preview_port FROM recipe_versions WHERE id = ?`, id).Scan(&cmd, &port); err != nil {
			t.Fatal(err)
		}
		return
	}
	if cmd, port := get("d1"); !strings.HasPrefix(cmd, "streamlit run app.py") || !strings.Contains(cmd, "{{preview.port}}") || port != 8501 {
		t.Errorf("a versão da Receita padrão sem comando deveria ser preenchida: %q %d", cmd, port)
	}
	if cmd, port := get("d2"); cmd != "meu comando" || port != 0 {
		t.Errorf("comando já definido não pode mudar: %q %d", cmd, port)
	}
	if cmd, port := get("x1"); cmd != "" || port != 0 {
		t.Errorf("Receita personalizada não pode mudar: %q %d", cmd, port)
	}
}
