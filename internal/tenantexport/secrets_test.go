package tenantexport

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

// Toda coluna cifrada do esquema do tenant precisa estar no inventário: a exportação zera as do inventário e a importação
// de instalações as regrava. Uma migração que acrescente uma coluna cifrada sem registrá-la aqui faria um segredo vazar num
// pacote de exportação, por isso o teste lê o esquema já migrado e compara.
func TestInventoryCoversEncryptedColumns(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	inInventory := map[string]bool{}
	for _, c := range secrets.Inventory {
		inInventory[c.Table+"."+c.Column] = true
	}
	rows, err := d.Read.QueryContext(ctx, `SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var table, col string
		if err := rows.Scan(&table, &col); err != nil {
			t.Fatal(err)
		}
		key := table + "." + col
		seen[key] = true
		if (strings.HasSuffix(col, "_enc") || strings.HasSuffix(col, "_sealed")) && !inInventory[key] {
			t.Errorf("a coluna cifrada %s não está em secrets.Inventory", key)
		}
	}
	for key := range inInventory {
		if !seen[key] {
			t.Errorf("secrets.Inventory aponta para %s, que não existe no esquema", key)
		}
	}
}
