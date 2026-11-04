package platformdb

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/averitor/averitor/internal/db"
)

// A 0008 (spec 007) só acrescenta colunas nulas: tenants existentes ficam sem exceção de limite e sem pasta de backup.
func TestVolumeLimitsMigrationIsAdditive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), FileName)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "0008") {
			continue
		}
		b, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		old["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	d, err := db.OpenFS(ctx, path, old, "migrations", db.Options{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1', 'acme', 'Acme', 'active', 't')`); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	for i := 0; i < 2; i++ { // a segunda abertura prova que reaplicar é inofensivo
		d, err = db.OpenFS(ctx, path, migrationsFS, "migrations", db.Options{ReadConns: 1})
		if err != nil {
			t.Fatal(err)
		}
		var lim, folder *string
		if err := d.Read.QueryRowContext(ctx, `SELECT CAST(volume_limit_bytes AS TEXT), backup_folder FROM tenants WHERE id = 't1'`).Scan(&lim, &folder); err != nil {
			t.Fatal(err)
		}
		if lim != nil || folder != nil {
			t.Fatalf("colunas novas deveriam ser NULL: %v %v", lim, folder)
		}
		_ = d.Close()
	}
}
