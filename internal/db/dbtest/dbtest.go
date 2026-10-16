// Package dbtest oferece um banco temporário para os testes dos demais pacotes.
package dbtest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/db"
)

// Open abre um banco SQLite temporário, já migrado, e o fecha ao fim do teste.
func Open(t testing.TB) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("abrir banco de teste: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// SeedOrg cria uma organização e devolve o id.
func SeedOrg(t testing.TB, d *db.DB) string {
	t.Helper()
	id := db.NewID()
	if _, err := d.Write.Exec(`INSERT INTO orgs (id, name, created_at) VALUES (?, 'Teste', ?)`, id, db.Now()); err != nil {
		t.Fatalf("criar organização: %v", err)
	}
	return id
}

// SeededApp reúne os ids criados por SeedApp.
type SeededApp struct{ Org, Area, Recipe, Version, Conn, App string }

// SeedApp cria uma área, uma Receita (com a mesma conexão de repositório e de publicação) e um app protegido, para
// testes que só precisam de um app existente.
func SeedApp(t testing.TB, d *db.DB, orgID, name string) SeededApp {
	t.Helper()
	s := SeededApp{Org: orgID, Area: db.NewID(), Recipe: db.NewID(), Version: db.NewID(), Conn: db.NewID(), App: db.NewID()}
	now := db.Now()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO connections (id, org_id, kind, provider, name) VALUES (?, ?, 'repo', 'gitea', ?)`, []any{s.Conn, orgID, "conn-" + s.Conn}},
		{`INSERT INTO areas (id, org_id, name, slug, created_at) VALUES (?, ?, 'Financeiro', ?, ?)`, []any{s.Area, orgID, "fin-" + s.Area, now}},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES (?, ?, ?, ?)`, []any{s.Recipe, orgID, "R-" + s.Recipe, now}},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES (?, ?, 1, ?, ?, ?)`,
			[]any{s.Version, s.Recipe, s.Conn, s.Conn, now}},
		{`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at, visibility) VALUES (?, ?, ?, ?, ?, ?, ?, 'protected')`,
			[]any{s.App, orgID, s.Area, s.Recipe, s.Version, name, now}},
	} {
		if _, err := d.Write.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("semear app: %v", err)
		}
	}
	return s
}
