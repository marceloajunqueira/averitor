package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// OpenTest abre um banco temporário e o fecha ao fim do teste.
func OpenTest(t testing.TB) *DB {
	t.Helper()
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("abrir banco: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestMigrateIsIdempotent(t *testing.T) {
	d := OpenTest(t)
	ctx := context.Background()
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("segunda migração: %v", err)
	}
	files, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Read.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("esperava %d migrações registradas, tem %d (%v)", len(files), n, err)
	}
}

func TestJournalModeIsWAL(t *testing.T) {
	d := OpenTest(t)
	var mode string
	if err := d.Write.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || strings.ToLower(mode) != "wal" {
		t.Fatalf("journal_mode = %q (%v)", mode, err)
	}
}

func seedOrgAreaRecipe(t *testing.T, d *DB) (orgID, areaID, recipeID, versionID string) {
	t.Helper()
	ctx := context.Background()
	orgID, areaID, recipeID, versionID = NewID(), NewID(), NewID(), NewID()
	connID := NewID()
	stmts := []struct {
		q    string
		args []any
	}{
		{`INSERT INTO orgs (id, name, created_at) VALUES (?, 'Acme', ?)`, []any{orgID, Now()}},
		{`INSERT INTO areas (id, org_id, name, slug, created_at) VALUES (?, ?, 'Financeiro', 'financeiro', ?)`, []any{areaID, orgID, Now()}},
		{`INSERT INTO connections (id, org_id, kind, provider, name) VALUES (?, ?, 'repo', 'gitea', 'gitea')`, []any{connID, orgID}},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES (?, ?, 'Padrão', ?)`, []any{recipeID, orgID, Now()}},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES (?, ?, 1, ?, ?, ?)`, []any{versionID, recipeID, connID, connID, Now()}},
	}
	for _, s := range stmts {
		if _, err := d.Write.ExecContext(ctx, s.q, s.args...); err != nil {
			t.Fatalf("%s: %v", s.q, err)
		}
	}
	return
}

func TestAppNameConstraints(t *testing.T) {
	d := OpenTest(t)
	org, area, recipe, version := seedOrgAreaRecipe(t, d)
	insert := func(name string) error {
		_, err := d.Write.Exec(`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			NewID(), org, area, recipe, version, name, Now())
		return err
	}
	for _, ok := range []string{"meu-app", "app_2", "a", "9lives"} {
		if err := insert(ok); err != nil {
			t.Errorf("nome válido %q rejeitado: %v", ok, err)
		}
	}
	for _, bad := range []string{"Meu-App", "-app", "_app", "app name", "app.name", "", strings.Repeat("a", 64), "açaí"} {
		if err := insert(bad); err == nil {
			t.Errorf("nome inválido %q aceito", bad)
		}
	}
	if err := insert("meu-app"); err == nil {
		t.Error("nome duplicado na organização deve ser rejeitado")
	}
}

func TestEnumConstraints(t *testing.T) {
	d := OpenTest(t)
	org, _, _, _ := seedOrgAreaRecipe(t, d)
	if _, err := d.Write.Exec(`INSERT INTO users (id, org_id, email, role, created_at) VALUES (?, ?, 'a@x.com', 'root', ?)`, NewID(), org, Now()); err == nil {
		t.Error("papel inválido aceito")
	}
	if _, err := d.Write.Exec(`INSERT INTO users (id, org_id, email, role, created_at) VALUES (?, ?, 'a@x.com', 'admin', ?)`, NewID(), org, Now()); err != nil {
		t.Errorf("papel admin rejeitado: %v", err)
	}
	if _, err := d.Write.Exec(`INSERT INTO users (id, org_id, email, role, created_at) VALUES (?, ?, 'a@x.com', 'user', ?)`, NewID(), org, Now()); err == nil {
		t.Error("e-mail duplicado na organização aceito")
	}
	if _, err := d.Write.Exec(`INSERT INTO alerts (id, org_id, kind, message_key, created_at) VALUES (?, ?, 'outro', 'k', ?)`, NewID(), org, Now()); err == nil {
		t.Error("tipo de alerta inválido aceito")
	}
}

func TestNewIDIsSortableAndUnique(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for i := 0; i < 1000; i++ {
		id := NewID()
		if len(id) != 32 || seen[id] {
			t.Fatalf("id inválido ou repetido: %q", id)
		}
		seen[id] = true
		if i%100 == 0 && prev != "" && id[:8] < prev[:8] {
			t.Fatalf("ids devem ser ordenáveis por tempo: %q < %q", id, prev)
		}
		prev = id
	}
}

// A migração 0013 recria connections (novo tipo e provedor): os dados e as ligações de quem já usa precisam sobreviver.
func TestAccessMigrationKeepsConnectionsAndTheirReferences(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)", path)
	w, err := sql.Open("sqlite", dsn)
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
		if e.Name() >= "0013_" || !strings.HasSuffix(e.Name(), ".sql") {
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
		`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{"a":1}'), ('c2', 'o1', 'publisher', 'coolify', 'p', '{}')`,
		`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('r1', 'o1', 'Web', 'x')`,
	} {
		if _, err := w.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var refs int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_list('recipe_versions') WHERE "table" = 'connections'`).Scan(&refs); err != nil || refs == 0 {
		t.Fatalf("recipe_versions deveria referenciar connections: %d %v", refs, err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md, created_at)
		VALUES ('v1', 'r1', 1, 'c1', 'c2', '', 'x')`); err != nil {
		t.Skipf("colunas de recipe_versions mudaram; ajuste o teste: %v", err)
	}

	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("migrar: %v", err)
	}
	var cfg string
	if err := w.QueryRowContext(ctx, `SELECT config FROM connections WHERE id = 'c1'`).Scan(&cfg); err != nil || cfg != `{"a":1}` {
		t.Fatalf("conexão perdida: %q %v", cfg, err)
	}
	var fk int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Fatalf("referências quebradas: %d %v", fk, err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO connections (id, org_id, kind, provider, name) VALUES ('c3', 'o1', 'access', 'cloudflare', 'cf')`); err != nil {
		t.Fatalf("novo tipo deve ser aceito: %v", err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO connections (id, org_id, kind, provider, name) VALUES ('c4', 'o1', 'outro', 'cloudflare', 'x')`); err == nil {
		t.Fatal("tipo desconhecido deve continuar recusado")
	}
	// apagar uma conexão em uso continua barrado pela chave estrangeira
	if _, err := w.ExecContext(ctx, `DELETE FROM connections WHERE id = 'c1'`); err == nil {
		t.Fatal("conexão em uso não pode ser apagada")
	}
}
