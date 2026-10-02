// Package dbtest oferece um banco temporário para os testes dos demais pacotes.
package dbtest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/craftero/craftero/internal/db"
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
