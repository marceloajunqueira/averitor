package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newPool(t *testing.T, max int) *Pool {
	t.Helper()
	p := NewPool(t.TempDir(), PoolOptions{MaxOpen: max, Grace: -1})
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestRoutedDBsNeverShareDataBetweenTenants(t *testing.T) {
	p := newPool(t, 8)
	d := p.DB()
	var wg sync.WaitGroup
	for _, id := range []string{"tenant-a", "tenant-b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := WithTenant(context.Background(), id)
			for i := 0; i < 20; i++ {
				if _, err := d.Write.ExecContext(ctx, `INSERT INTO orgs (id, name, created_at) VALUES (?, ?, ?)`, NewID(), id, Now()); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	for _, id := range []string{"tenant-a", "tenant-b"} {
		ctx := WithTenant(context.Background(), id)
		var n, own int
		if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(1), SUM(name = ?) FROM orgs`, id).Scan(&n, &own); err != nil {
			t.Fatal(err)
		}
		if n != 20 || own != 20 {
			t.Errorf("%s: %d linhas, %d dele; esperava 20 e 20", id, n, own)
		}
	}
	for _, id := range []string{"tenant-a", "tenant-b"} {
		if _, err := os.Stat(filepath.Join(p.root, "tenants", id, "tenant.db")); err != nil {
			t.Errorf("arquivo do %s: %v", id, err)
		}
	}
}

func TestQueriesWithoutTenantFail(t *testing.T) {
	d := newPool(t, 4).DB()
	ctx := context.Background()
	if _, err := d.Write.ExecContext(ctx, `SELECT 1`); !errors.Is(err, ErrNoTenant) {
		t.Errorf("ExecContext sem tenant: %v", err)
	}
	if _, err := d.Read.QueryContext(ctx, `SELECT 1`); !errors.Is(err, ErrNoTenant) {
		t.Errorf("QueryContext sem tenant: %v", err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT 1`).Scan(&n); !errors.Is(err, ErrNoTenant) {
		t.Errorf("QueryRowContext sem tenant: %v", err)
	}
	if err := d.Read.QueryRow(`SELECT 1`).Scan(&n); !errors.Is(err, ErrNoTenant) {
		t.Errorf("QueryRow sem contexto: %v", err)
	}
	if _, err := d.Write.BeginTx(ctx, nil); !errors.Is(err, ErrNoTenant) {
		t.Errorf("BeginTx sem tenant: %v", err)
	}
}

func TestInvalidTenantIDIsRejected(t *testing.T) {
	d := newPool(t, 4).DB()
	for _, id := range []string{"../x", "a/b", "", "a b", "x.y"} {
		ctx := WithTenant(context.Background(), id)
		var n int
		if err := d.Read.QueryRowContext(ctx, `SELECT 1`).Scan(&n); err == nil {
			t.Errorf("id %q deveria ser recusado", id)
		}
	}
}

func TestPoolRespectsMaxOpenForIdleTenants(t *testing.T) {
	p := newPool(t, 2)
	d := p.DB()
	for _, id := range []string{"t1", "t2", "t3", "t4"} {
		var n int
		if err := d.Read.QueryRowContext(WithTenant(context.Background(), id), `SELECT 1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.OpenCount(); got > 2 {
		t.Errorf("abertos = %d, o teto é 2", got)
	}
	// o mais antigo foi fechado, mas reabre sozinho e mantém os dados
	ctx := WithTenant(context.Background(), "t1")
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO orgs (id, name, created_at) VALUES ('x', 'n', ?)`, Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t2", "t3", "t4"} {
		var n int
		_ = d.Read.QueryRowContext(WithTenant(context.Background(), id), `SELECT 1`).Scan(&n)
	}
	var name string
	if err := d.Read.QueryRowContext(ctx, `SELECT name FROM orgs WHERE id = 'x'`).Scan(&name); err != nil || name != "n" {
		t.Errorf("dados depois de reabrir = %q, %v", name, err)
	}
}

func TestEvictionDoesNotBreakTransactionInProgress(t *testing.T) {
	p := newPool(t, 1)
	d := p.DB()
	ctxA := WithTenant(context.Background(), "ta")
	tx, err := d.Write.BeginTx(ctxA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctxA, `INSERT INTO orgs (id, name, created_at) VALUES ('a1', 'a', ?)`, Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"tb", "tc"} {
		var n int
		if err := d.Read.QueryRowContext(WithTenant(context.Background(), id), `SELECT 1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("a transação em andamento foi interrompida: %v", err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctxA, `SELECT COUNT(1) FROM orgs WHERE id = 'a1'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("linha da transação: %d, %v", n, err)
	}
}

func TestSweepClosesIdleTenants(t *testing.T) {
	now := time.Now()
	p := NewPool(t.TempDir(), PoolOptions{MaxOpen: 8, Grace: -1, IdleTimeout: time.Minute, Now: func() time.Time { return now }})
	t.Cleanup(func() { _ = p.Close() })
	var n int
	if err := p.DB().Read.QueryRowContext(WithTenant(context.Background(), "t1"), `SELECT 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	p.Sweep()
	if got := p.OpenCount(); got != 0 {
		t.Errorf("abertos depois do Sweep = %d", got)
	}
}

func TestMigrateAllIsolatesFailures(t *testing.T) {
	p := newPool(t, 8)
	bad := p.Path("ruim")
	if err := os.MkdirAll(filepath.Dir(bad), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("isto não é um banco SQLite, é só texto suficiente para falhar a abertura do arquivo"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := p.MigrateAll(context.Background(), []string{"bom1", "ruim", "bom2"}, 2)
	if len(res) != 1 || res["ruim"] == nil {
		t.Fatalf("resultado = %v; esperava falha só de \"ruim\"", res)
	}
	for _, id := range []string{"bom1", "bom2"} {
		var n int
		if err := p.DB().Read.QueryRowContext(WithTenant(context.Background(), id), `SELECT COUNT(1) FROM schema_migrations`).Scan(&n); err != nil || n == 0 {
			t.Errorf("%s migrado? n=%d err=%v", id, n, err)
		}
	}
}

func TestDBForUsesTheDefaultTenantWhenTheContextHasNone(t *testing.T) {
	p := newPool(t, 4)
	d := p.DBFor("unico")
	if _, err := d.Write.Exec(`INSERT INTO orgs (id, name, created_at) VALUES ('o', 'padrão', ?)`, Now()); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := d.Read.QueryRow(`SELECT name FROM orgs WHERE id = 'o'`).Scan(&name); err != nil || name != "padrão" {
		t.Fatalf("sem contexto: %q %v", name, err)
	}
	// um tenant no contexto vence o padrão
	other := WithTenant(context.Background(), "outro")
	var n int
	if err := d.Read.QueryRowContext(other, `SELECT COUNT(1) FROM orgs`).Scan(&n); err != nil || n != 0 {
		t.Errorf("o tenant do contexto deveria vencer: n=%d err=%v", n, err)
	}
}

func TestSingleFileDBStillWorksAsBefore(t *testing.T) {
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Write.Exec(`INSERT INTO orgs (id, name, created_at) VALUES ('o', 'n', ?)`, Now()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Read.QueryRow(`SELECT COUNT(1) FROM orgs`).Scan(&n); err != nil || n != 1 {
		t.Errorf("n=%d err=%v", n, err)
	}
}
