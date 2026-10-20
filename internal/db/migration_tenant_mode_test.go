package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestTenantModeMigrationKeepsDataAndAddsTheNewColumns aplica as migrações até a 0023, grava dados de uma instalação
// atual (pessoa, sessão, auditoria, ambiente e alerta) e confere que a 0024 os preserva e acrescenta o que a spec 004 usa.
func TestTenantModeMigrationKeepsDataAndAddsTheNewColumns(t *testing.T) {
	ctx := context.Background()
	w, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "legacy.db")+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetMaxOpenConns(1)
	d := &DB{Write: w, Read: w}
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("migrations/*.sql")
	sort.Strings(files)
	for _, f := range files {
		if strings.HasSuffix(f, "0024_tenant_mode.sql") {
			break
		}
		body, _ := os.ReadFile(f)
		if _, err := w.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		_, _ = w.ExecContext(ctx, `INSERT INTO schema_migrations VALUES (?, 'x')`, filepath.Base(f))
	}
	for _, q := range []string{
		`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`,
		`INSERT INTO users (id, org_id, email, name, role, created_at) VALUES ('u1', 'o1', 'a@acme.com', 'A', 'admin', 'x')`,
		`INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES ('s1', 'u1', 'x', 'y')`,
		`INSERT INTO audit_log (id, org_id, ts, action) VALUES ('l1', 'o1', 'x', 'app.create')`,
		`INSERT INTO alerts (id, org_id, kind, message_key, created_at) VALUES ('al1', 'o1', 'disk_limit', 'alert.disk_limit', 'x')`,
	} {
		if _, err := w.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("migrar: %v", err)
	}

	var kind, scope string
	var via int
	if err := w.QueryRowContext(ctx, `SELECT kind FROM users WHERE id = 'u1'`).Scan(&kind); err != nil || kind != "person" {
		t.Errorf("users.kind = %q, %v", kind, err)
	}
	if err := w.QueryRowContext(ctx, `SELECT scope FROM sessions WHERE id = 's1'`).Scan(&scope); err != nil || scope != "full" {
		t.Errorf("sessions.scope = %q, %v", scope, err)
	}
	if err := w.QueryRowContext(ctx, `SELECT via_support FROM audit_log WHERE id = 'l1'`).Scan(&via); err != nil || via != 0 {
		t.Errorf("audit_log.via_support = %d, %v", via, err)
	}
	var kept string
	if err := w.QueryRowContext(ctx, `SELECT kind FROM alerts WHERE id = 'al1'`).Scan(&kept); err != nil || kept != "disk_limit" {
		t.Fatalf("o alerta existente se perdeu: %q %v", kept, err)
	}
	for _, k := range []string{"tenant_limit_80", "tenant_limit_100", "workspace_hard_limit", "ai_cap", "ai_platform_quota", "legacy_ai_key", "tenant_suspended"} {
		if _, err := w.ExecContext(ctx, `INSERT INTO alerts (id, org_id, kind, message_key, created_at) VALUES (?, 'o1', ?, 'k', 'x')`, "n-"+k, k); err != nil {
			t.Errorf("tipo de alerta %s deveria ser aceito: %v", k, err)
		}
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO alerts (id, org_id, kind, message_key, created_at) VALUES ('bad', 'o1', 'outro', 'k', 'x')`); err == nil {
		t.Error("tipo de alerta desconhecido deve continuar recusado")
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO users (id, org_id, email, role, created_at, kind) VALUES ('u2', 'o1', 's@x', 'admin', 'x', 'support')`); err != nil {
		t.Errorf("usuário de suporte deveria ser aceito: %v", err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO users (id, org_id, email, role, created_at, kind) VALUES ('u3', 'o1', 't@x', 'admin', 'x', 'outro')`); err == nil {
		t.Error("kind de usuário desconhecido deve ser recusado")
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO sessions (id, user_id, created_at, expires_at, scope) VALUES ('s2', 'u1', 'x', 'y', 'bootstrap')`); err != nil {
		t.Errorf("sessão bootstrap deveria ser aceita: %v", err)
	}
	if _, err := w.ExecContext(ctx, `INSERT INTO sessions (id, user_id, created_at, expires_at, scope) VALUES ('s3', 'u1', 'x', 'y', 'outro')`); err == nil {
		t.Error("escopo de sessão desconhecido deve ser recusado")
	}
	var fk int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Errorf("referências quebradas: %d %v", fk, err)
	}
}
