package db

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoSQLDBOutsideTheDBPackages impede contornar o roteamento por tenant: fora de internal/db e de internal/platformdb ninguém
// declara *sql.DB (use db.Conn, que escolhe o banco do tenant pelo contexto).
func TestNoSQLDBOutsideTheDBPackages(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if d.IsDir() && (rel == "internal/db" || rel == "internal/platformdb") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), "*sql.DB") {
				t.Errorf("%s declara *sql.DB; use db.Conn", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
