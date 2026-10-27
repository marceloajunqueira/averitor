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

// Aplica 0001–0005, grava tenants e colocações e confirma que a 0006 (servidor por tenant e cotas, spec 006) é aditiva e faz o backfill.
func TestTenantServersAndQuotasMigrationBackfillsAndIsAdditive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), FileName)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "0006") {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const host = `INSERT INTO workspace_hosts (id, kind, name, created_at, updated_at) VALUES (?, ?, ?, 't', 't')`
	exec(host, "local", "local", "Servidor local")
	exec(host, "h1", "remote", "vps-1")
	exec(host, "h2", "remote", "vps-2")
	const tenant = `INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, ?, ?, 'active', 't')`
	for _, id := range []string{"t1", "t2", "t3"} {
		exec(tenant, id, id+"slug", id)
	}
	const place = `INSERT INTO host_placements (tenant_id, app_id, host_id, placed_at, updated_at) VALUES (?, ?, ?, 't', 't')`
	exec(place, "t1", "a1", "h1")
	exec(place, "t1", "a2", "h1")
	exec(place, "t1", "a3", "h2") // o servidor mais frequente do t1 é o h1
	exec(place, "t2", "b1", "h2")
	_ = d.Close() // t3 não tem colocações

	d, err = db.OpenFS(ctx, path, migrationsFS, "migrations", db.Options{ReadConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hostOf := func(id string) string {
		var h *string
		if err := d.Read.QueryRowContext(ctx, `SELECT host_id FROM tenants WHERE id = ?`, id).Scan(&h); err != nil {
			t.Fatal(err)
		}
		if h == nil {
			return "<nulo>"
		}
		return *h
	}
	for id, want := range map[string]string{"t1": "h1", "t2": "h2", "t3": "local"} {
		if got := hostOf(id); got != want {
			t.Errorf("host do tenant %s = %s, esperado %s", id, got, want)
		}
	}

	// colunas novas com os padrões do data-model
	var cpu int
	if err := d.Read.QueryRowContext(ctx, `SELECT cpu_millis FROM host_placements WHERE app_id = 'a1'`).Scan(&cpu); err != nil || cpu != 0 {
		t.Fatalf("cpu_millis = %d, %v", cpu, err)
	}
	var cpus int
	var pct float64
	var origins string
	if err := d.Read.QueryRowContext(ctx, `SELECT cpus, cpu_percent, allowed_origins FROM workspace_hosts WHERE id = 'h1'`).Scan(&cpus, &pct, &origins); err != nil || cpus != 0 || pct != 0 || origins != "" {
		t.Fatalf("workspace_hosts: %d %v %q %v", cpus, pct, origins, err)
	}
	// tabelas novas vazias
	for _, tbl := range []string{"tenant_limits", "tenant_usage", "tenant_limit_state", "tenant_moves", "tenant_move_apps", "host_samples"} {
		var n int
		if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+tbl).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: n=%d err=%v", tbl, n, err)
		}
	}

	// tenant_limit_state: limite e faixa válidos
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_limit_state (tenant_id, "limit", band, updated_at) VALUES ('t1', 'memory', 80, 't')`); err != nil {
		t.Fatalf("faixa 80 deveria ser aceita: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_limit_state (tenant_id, "limit", band, updated_at) VALUES ('t1', 'banana', 80, 't')`); err == nil {
		t.Fatal("limite desconhecido deveria ser recusado")
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_limit_state (tenant_id, "limit", band, updated_at) VALUES ('t1', 'cpu', 50, 't')`); err == nil {
		t.Fatal("faixa fora de 0, 80 e 100 deveria ser recusada")
	}

	// tenant_limits: "≥ 1; NULL = sem limite"
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_limits (tenant_id, memory_mb, updated_at) VALUES ('t1', 2048, 't')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_limits (tenant_id, memory_mb, updated_at) VALUES ('t2', 0, 't')`); err == nil {
		t.Fatal("limite 0 deveria ser recusado")
	}

	// índices de tenant_moves: um ativo por tenant e um em andamento em toda a central
	const mv = `INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES (?, ?, 'h1', 'h2', ?, 't')`
	if _, err := d.Write.ExecContext(ctx, mv, "m1", "t1", "queued"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, mv, "m2", "t1", "stopping"); err == nil {
		t.Fatal("dois movimentos ativos do mesmo tenant deveriam ser recusados")
	}
	if _, err := d.Write.ExecContext(ctx, mv, "m3", "t2", "copying"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, mv, "m4", "t3", "stopping"); err == nil {
		t.Fatal("dois movimentos em andamento na central deveriam ser recusados")
	}
	if _, err := d.Write.ExecContext(ctx, mv, "m5", "t3", "queued"); err != nil {
		t.Fatalf("na fila pode haver vários: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_move_apps (move_id, app_id, from_host, state) VALUES ('m1', 'a1', 'h1', 'banana')`); err == nil {
		t.Fatal("estado desconhecido de app deveria ser recusado")
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO tenant_move_apps (move_id, app_id, from_host, state) VALUES ('m1', 'a1', 'h1', 'copied')`); err != nil {
		t.Fatal(err)
	}

	// reaplicar não falha (o migrador é idempotente)
	_ = d.Close()
	d, err = db.OpenFS(ctx, path, migrationsFS, "migrations", db.Options{ReadConns: 1})
	if err != nil {
		t.Fatalf("reabrir: %v", err)
	}
}
