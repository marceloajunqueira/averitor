package db

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// A 0029 recria metrics_samples para aceitar 'published' sem perder nenhuma amostra e cria as tabelas do backup dos apps publicados vazias.
func TestPublishedBackupsMigrationKeepsSamplesAndAllowsPublishedScope(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tenant.db")
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "0029") {
			continue
		}
		b, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		old["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	d, err := OpenFS(ctx, path, old, "migrations", Options{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES ('2026-11-01T00:00:00Z', 'server', NULL, 10, 20, 0)`)
	exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES ('2026-11-01T00:01:00Z', 'workspace', 'w1', 30, 40, 50)`)
	_ = d.Close()

	d, err = OpenFS(ctx, path, migrationsFS, "migrations", Options{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var n, mem, disk int
	if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM metrics_samples`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("amostras = %d, %v", n, err)
	}
	if err := d.Read.QueryRowContext(ctx, `SELECT mem_bytes, disk_bytes FROM metrics_samples WHERE scope='workspace' AND workspace_id='w1'`).Scan(&mem, &disk); err != nil || mem != 30 || disk != 50 {
		t.Fatalf("amostra do workspace: %d %d %v", mem, disk, err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis) VALUES ('t', 'published', 'a1', 1, 2)`); err != nil {
		t.Fatalf("scope published deveria ser aceito: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO metrics_samples (ts, scope) VALUES ('t', 'outro')`); err == nil {
		t.Fatal("scope inválido deveria ser recusado")
	}
	var idx int
	if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='index' AND name='metrics_ts'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("índice metrics_ts: %d %v", idx, err)
	}
	for _, tbl := range []string{"published_backup_settings", "published_backup_state", "published_backup_runs"} {
		if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+tbl).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: n=%d err=%v", tbl, n, err)
		}
	}
	// restrições do data-model
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO published_backup_runs (id, app_id, kind, status, started_at) VALUES ('r1', 'a', 'auto', 'ok', 't')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO published_backup_runs (id, app_id, kind, status, started_at) VALUES ('r2', 'a', 'weekly', 'ok', 't')`); err == nil {
		t.Fatal("kind inválido deveria ser recusado")
	}
}
