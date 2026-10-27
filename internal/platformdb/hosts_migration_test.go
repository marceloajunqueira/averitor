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

// Aplica 0001–0004, grava um alerta e confirma que a 0005 (hosts de ambientes) preserva os dados e aceita os novos tipos (spec 005, R10).
func TestHostsMigrationKeepsExistingDataAndIsAdditive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), FileName)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "0005") || strings.HasPrefix(e.Name(), "0006") {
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
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO platform_alerts (id, kind, severity, message_key, created_at) VALUES ('a1', 'server_capacity', 'high', 'k', '2026-10-27T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	d, err = db.OpenFS(ctx, path, migrationsFS, "migrations", db.Options{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM platform_alerts WHERE id = 'a1' AND kind = 'server_capacity'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("o alerta anterior deveria continuar: n=%d err=%v", n, err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO platform_alerts (id, kind, severity, message_key, created_at) VALUES ('a2', 'host_unavailable', 'high', 'k', '2026-10-27T00:00:00Z')`); err != nil {
		t.Fatalf("o alerta de host deveria ser aceito: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO platform_alerts (id, kind, severity, message_key, created_at) VALUES ('a3', 'banana', 'high', 'k', '2026-10-27T00:00:00Z')`); err == nil {
		t.Fatal("um tipo de alerta desconhecido deveria ser recusado")
	}

	const host = `INSERT INTO workspace_hosts (id, kind, name, mem_limit_pct, created_at, updated_at) VALUES (?, 'remote', ?, ?, 't', 't')`
	if _, err := d.Write.ExecContext(ctx, host, "h1", "um", 90); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, host, "h2", "dois", 49); err == nil {
		t.Fatal("limite de segurança abaixo de 50 deveria ser recusado")
	}
	if _, err := d.Write.ExecContext(ctx, host, "h3", "um", 90); err == nil {
		t.Fatal("o nome do host é único")
	}

	const move = `INSERT INTO host_moves (id, tenant_id, app_id, from_host, to_host, state, started_at) VALUES (?, 't', 'app1', 'h1', 'h1', ?, 't')`
	if _, err := d.Write.ExecContext(ctx, move, "m1", "copying"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, move, "m2", "verifying"); err == nil {
		t.Fatal("só um movimento ativo por ambiente")
	}
	if _, err := d.Write.ExecContext(ctx, move, "m3", "failed"); err != nil {
		t.Fatalf("movimentos encerrados não contam como ativos: %v", err)
	}
}
