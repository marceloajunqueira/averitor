package db

import (
	"context"
	"path/filepath"
	"testing"
)

// A 0025 só acrescenta tabelas: uma instalação existente não perde nem altera nada ao recebê-la.
func TestAIProxyMigrationOnlyAddsTables(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "tenant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, table := range []string{"ai_credentials", "ai_usage_events"} {
		var n int
		if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("tabela %s: %d %v", table, n, err)
		}
	}
	// ai_keys continua como era: sem coluna de origem e com o segredo obrigatório
	rows, err := d.Read.QueryContext(ctx, `SELECT name, "notnull" FROM pragma_table_info('ai_keys')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols := map[string]int{}
	for rows.Next() {
		var name string
		var notNull int
		if err := rows.Scan(&name, &notNull); err != nil {
			t.Fatal(err)
		}
		cols[name] = notNull
	}
	if _, ok := cols["origin"]; ok || cols["api_key_enc"] != 1 {
		t.Errorf("ai_keys foi alterada: %v", cols)
	}
	// o CHECK de estimated recusa valores fora de 0 e 1
	_, err = d.Write.ExecContext(ctx, `INSERT INTO ai_usage_events (id, at, app_id, ai_key_id, estimated) VALUES ('e1', 'x', 'a', 'k', 2)`)
	if err == nil {
		t.Error("estimated = 2 deveria ser recusado")
	}
}
