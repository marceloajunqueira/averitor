package platformdb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
)

func key() []byte { return bytes.Repeat([]byte{9}, 32) }

func count(t *testing.T, path, table string) int {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("%s: %v", table, err)
	}
	return n
}

func TestMigrateLegacyMovesTheDatabaseIntoTheFirstTenant(t *testing.T) {
	dir := t.TempDir()
	inst := legacyfixture.Build(t, dir, key())
	before := map[string]int{}
	for _, tb := range []string{"orgs", "users", "areas", "apps", "workspaces", "ai_keys", "connections"} {
		before[tb] = count(t, inst.DBPath, tb)
	}

	res, err := MigrateLegacy(context.Background(), LegacyOptions{DataDir: dir, PublicURL: "https://averitor.acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Migrated || res.TenantID != inst.OrgID || res.Slug != "averitor" {
		t.Fatalf("resultado = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, LegacyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Error("o averitor.db deveria ter sido renomeado")
	}
	if _, err := os.Stat(filepath.Join(dir, LegacyBackup)); err != nil {
		t.Errorf("faltou o %s: %v", LegacyBackup, err)
	}
	tenantFile := filepath.Join(dir, "tenants", inst.OrgID, "tenant.db")
	for tb, n := range before {
		if got := count(t, tenantFile, tb); got != n {
			t.Errorf("%s: %d linhas no tenant, %d na origem", tb, got, n)
		}
	}

	plat, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plat.Close()
	var state, slug string
	var legacy int
	if err := plat.Read.QueryRow(`SELECT state, slug, legacy_keys FROM tenants WHERE id = ?`, inst.OrgID).Scan(&state, &slug, &legacy); err != nil {
		t.Fatal(err)
	}
	if state != "active" || slug != "averitor" || legacy != 1 {
		t.Errorf("tenant = %s %s legacy=%d", state, slug, legacy)
	}
	var host, kind, mode string
	if err := plat.Read.QueryRow(`SELECT host, kind FROM tenant_hosts WHERE tenant_id = ?`, inst.OrgID).Scan(&host, &kind); err != nil || host != "averitor.acme.com" || kind != "primary" {
		t.Errorf("host = %q %q %v", host, kind, err)
	}
	if err := plat.Read.QueryRow(`SELECT value FROM install_meta WHERE key = 'mode'`).Scan(&mode); err != nil || mode != "standalone" {
		t.Errorf("modo = %q %v", mode, err)
	}

	again, err := MigrateLegacy(context.Background(), LegacyOptions{DataDir: dir, PublicURL: "https://averitor.acme.com"})
	if err != nil || again.Migrated {
		t.Errorf("segunda execução = %+v, %v; esperava nada a fazer", again, err)
	}
}

func TestMigrateLegacyResumesAfterFailureAtEveryStep(t *testing.T) {
	for _, failAt := range []string{"copy", "verify", "register", "rename"} {
		t.Run(failAt, func(t *testing.T) {
			dir := t.TempDir()
			inst := legacyfixture.Build(t, dir, key())
			boom := errors.New("queda simulada")
			_, err := MigrateLegacy(context.Background(), LegacyOptions{DataDir: dir, PublicURL: "https://averitor.acme.com",
				Step: func(s string) error {
					if s == failAt {
						return boom
					}
					return nil
				}})
			if !errors.Is(err, boom) {
				t.Fatalf("erro = %v", err)
			}
			// antes da renomeação final o banco anterior continua intacto
			if failAt != "rename" {
				if got := count(t, inst.DBPath, "users"); got != inst.Users {
					t.Fatalf("o averitor.db mudou: %d pessoas", got)
				}
			}
			res, err := MigrateLegacy(context.Background(), LegacyOptions{DataDir: dir, PublicURL: "https://averitor.acme.com"})
			// a queda depois da renomeação final deixa a migração já completa: a retomada não tem o que refazer
			if err != nil || (failAt != "rename" && !res.Migrated) {
				t.Fatalf("retomada = %+v, %v", res, err)
			}
			tenantFile := filepath.Join(dir, "tenants", inst.OrgID, "tenant.db")
			if got := count(t, tenantFile, "users"); got != inst.Users {
				t.Errorf("pessoas no tenant = %d, esperava %d", got, inst.Users)
			}
			plat, err := Open(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer plat.Close()
			var n int
			if err := plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants`).Scan(&n); err != nil || n != 1 {
				t.Errorf("tenants = %d, %v (não pode duplicar)", n, err)
			}
		})
	}
}

func TestMigrateLegacyRefusesMoreThanOneOrganization(t *testing.T) {
	dir := t.TempDir()
	inst := legacyfixture.Build(t, dir, key())
	d, err := db.Open(context.Background(), inst.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`INSERT INTO orgs (id, name, created_at) VALUES ('segunda', 'Outra', ?)`, db.Now()); err != nil {
		t.Fatal(err)
	}
	d.Close()
	_, err = MigrateLegacy(context.Background(), LegacyOptions{DataDir: dir, PublicURL: "https://x.acme.com"})
	if !errors.Is(err, ErrMultipleOrgs) {
		t.Fatalf("erro = %v", err)
	}
	if _, err := os.Stat(inst.DBPath); err != nil {
		t.Error("o averitor.db não pode ser tocado quando a migração é recusada")
	}
	if _, err := os.Stat(Path(dir)); err == nil {
		if plat, err := Open(context.Background(), dir); err == nil {
			var n int
			_ = plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants`).Scan(&n)
			plat.Close()
			if n != 0 {
				t.Errorf("tenants registrados apesar da recusa: %d", n)
			}
		}
	}
}

func TestMigrateLegacyDoesNothingWithoutALegacyDatabase(t *testing.T) {
	res, err := MigrateLegacy(context.Background(), LegacyOptions{DataDir: t.TempDir(), PublicURL: "https://x.acme.com"})
	if err != nil || res.Migrated {
		t.Errorf("= %+v, %v", res, err)
	}
}

func TestDeriveSlugAndHost(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://averitor.acme.com":      {"averitor", "averitor.acme.com"},
		"http://Meu_App.local:8080/":     {"meu-app", "meu_app.local"},
		"https://ab.example.com":         {"principal", "ab.example.com"},
		"nao é uma url":                  {"principal", "localhost"},
		"https://x.empresa.com.br:443/p": {"principal", "x.empresa.com.br"},
	} {
		slug, host := DeriveSlugHost(in)
		if slug != want[0] || host != want[1] {
			t.Errorf("DeriveSlugHost(%q) = %q, %q; esperava %q, %q", in, slug, host, want[0], want[1])
		}
	}
}
