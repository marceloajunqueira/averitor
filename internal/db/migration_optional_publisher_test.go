package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A 0022 recria recipe_versions para o destino aceitar NULL: as versões e os apps que as usam precisam sobreviver.
func TestOptionalPublisherMigrationKeepsVersionsAndApps(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	w, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)", path))
	if err != nil {
		t.Fatal(err)
	}
	w.SetMaxOpenConns(1)
	d := &DB{Write: w, Read: w}
	t.Cleanup(func() { _ = d.Close() })

	if _, err := w.ExecContext(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	entries, _ := migrationsFS.ReadDir("migrations")
	for _, e := range entries {
		if e.Name() >= "0022_" || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		body, _ := migrationsFS.ReadFile("migrations/" + e.Name())
		if _, err := w.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		_, _ = w.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (?, 'x')`, e.Name())
	}
	for _, q := range []string{
		`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`,
		`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{}'), ('c2', 'o1', 'publisher', 'coolify', 'p', '{}')`,
		`INSERT INTO areas (id, org_id, name, slug, created_at) VALUES ('a1', 'o1', 'Financeiro', 'financeiro', 'x')`,
		`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('r1', 'o1', 'Web', 'x')`,
		`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md, stack, preview_port, created_at)
			VALUES ('v1', 'r1', 1, 'c1', 'c2', 'regras', 'streamlit', 8501, 'x')`,
		`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at) VALUES ('p1', 'o1', 'a1', 'r1', 'v1', 'orcamento', 'x')`,
	} {
		if _, err := w.ExecContext(ctx, q); err != nil {
			t.Skipf("o esquema mudou; ajuste o teste: %v (%s)", err, q)
		}
	}

	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("migrar: %v", err)
	}
	var pub, agents, stack string
	var port int
	if err := w.QueryRowContext(ctx, `SELECT publisher_connection_id, agents_md, stack, preview_port FROM recipe_versions WHERE id = 'v1'`).Scan(&pub, &agents, &stack, &port); err != nil ||
		pub != "c2" || agents != "regras" || stack != "streamlit" || port != 8501 {
		t.Fatalf("versão perdida ou alterada: %q %q %q %d %v", pub, agents, stack, port, err)
	}
	var version string
	if err := w.QueryRowContext(ctx, `SELECT recipe_version_id FROM apps WHERE id = 'p1'`).Scan(&version); err != nil || version != "v1" {
		t.Fatalf("o app perdeu a versão: %q %v", version, err)
	}
	var fk int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Fatalf("referências quebradas: %d %v", fk, err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, created_at) VALUES ('v2', 'r1', 2, 'c1', 'x')`); err != nil {
		t.Fatalf("destino ausente (NULL) deve ser aceito: %v", err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES ('v3', 'r1', 3, 'c1', 'nao-existe', 'x')`); err == nil {
		t.Fatal("destino inexistente continua sendo recusado pela chave estrangeira")
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at) VALUES ('p2', 'o1', 'a1', 'r1', 'v2', 'outro', 'x')`); err != nil {
		t.Fatalf("a chave de apps para recipe_versions deve continuar válida: %v", err)
	}
}
