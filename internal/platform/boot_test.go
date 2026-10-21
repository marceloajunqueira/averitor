package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
)

func testConfig(dir string) *config.Config {
	return &config.Config{
		DataDir: dir, PublicURL: "https://averitor.acme.com", SecretKey: bytes.Repeat([]byte{3}, 32),
		TenantDBOpen: 16, BootstrapAdminEmail: "admin@acme.com",
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestBootCreatesTheSingleTenantOfAFreshStandaloneInstall(t *testing.T) {
	dir := t.TempDir()
	rt, err := Boot(context.Background(), testConfig(dir), quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if rt.Mode != Standalone || rt.TenantID == "" || rt.Legacy.Migrated {
		t.Fatalf("modo=%q tenant=%q legado=%+v", rt.Mode, rt.TenantID, rt.Legacy)
	}
	var slug, state string
	var legacy int
	if err := rt.Plat.Read.QueryRow(`SELECT slug, state, legacy_keys FROM tenants WHERE id = ?`, rt.TenantID).Scan(&slug, &state, &legacy); err != nil {
		t.Fatal(err)
	}
	if slug != "averitor" || state != "active" || legacy != 0 {
		t.Errorf("tenant = %s %s legado=%d", slug, state, legacy)
	}
	// a organização do banco do tenant tem o id do tenant, e o código que não passa o contexto continua funcionando
	var org string
	if err := rt.DB.Read.QueryRow(`SELECT id FROM orgs`).Scan(&org); err != nil || org != rt.TenantID {
		t.Errorf("organização = %q (%v), esperava %q", org, err, rt.TenantID)
	}
	ctx := orgctx.With(context.Background(), rt.TenantID)
	sealed, err := rt.Sealer.Seal(ctx, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := rt.Sealer.Open(context.Background(), sealed); err != nil || string(plain) != "x" {
		t.Errorf("o Sealer padrão deveria abrir sem tenant no contexto: %q %v", plain, err)
	}
}

func TestBootIsIdempotentAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	first, err := Boot(context.Background(), testConfig(dir), quiet())
	if err != nil {
		t.Fatal(err)
	}
	id := first.TenantID
	_ = first.Close()
	again, err := Boot(context.Background(), testConfig(dir), quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.TenantID != id {
		t.Errorf("o tenant mudou entre subidas: %q → %q", id, again.TenantID)
	}
	var n int
	if err := again.Plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants`).Scan(&n); err != nil || n != 1 {
		t.Errorf("tenants = %d, %v", n, err)
	}
}

func TestBootMultiTenantStartsWithoutATenantAndKnowsTheCentralHost(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Mode = config.ModeMultiTenant
	cfg.TenantDomain = "acme.com"
	cfg.PublicURL = "https://central.acme.com"
	rt, err := Boot(context.Background(), cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if rt.Mode != MultiTenant || rt.TenantID != "" {
		t.Fatalf("modo = %q, tenant único = %q", rt.Mode, rt.TenantID)
	}
	if c, _ := rt.Hosts.Classify("central.acme.com"); c != ClassCentral {
		t.Errorf("central = %v", c)
	}
	if _, err := rt.DB.Read.Query(`SELECT 1 FROM orgs`); err == nil {
		t.Error("o banco roteado do multi-tenant não pode responder sem tenant no contexto")
	}
	if n := len(rt.TenantIDs(context.Background())); n != 0 {
		t.Errorf("tenants ativos = %d", n)
	}
}

func TestBootMultiTenantNeedsTheCentralAddressAndTheTenantDomain(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Mode = config.ModeMultiTenant
	cfg.TenantDomain = ""
	if _, err := Boot(context.Background(), cfg, quiet()); err == nil {
		t.Fatal("sem TENANT_DOMAIN deveria recusar")
	}
}

func TestBootMultiTenantTakesAFailedMigrationOutWithoutStoppingTheOthers(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(dir)
	cfg.Mode = config.ModeMultiTenant
	cfg.TenantDomain = "acme.com"
	cfg.PublicURL = "https://central.acme.com"
	rt, err := Boot(context.Background(), cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bom", "ruim"} {
		if _, err := rt.Plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, ?, ?, 'active', ?)`, id, id+"aaa", id, db.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(rt.Pool.Path("ruim"), 0o750); err != nil { // um diretório no lugar do arquivo do banco
		t.Fatal(err)
	}
	_ = rt.Close()
	again, err := Boot(context.Background(), cfg, quiet())
	if err != nil {
		t.Fatalf("um tenant com migração falha não pode derrubar a plataforma: %v", err)
	}
	defer again.Close()
	var bom, ruim string
	_ = again.Plat.Read.QueryRow(`SELECT state FROM tenants WHERE id = 'bom'`).Scan(&bom)
	_ = again.Plat.Read.QueryRow(`SELECT state FROM tenants WHERE id = 'ruim'`).Scan(&ruim)
	if bom != "active" || ruim != StateMigrationFailed {
		t.Errorf("estados = %q e %q", bom, ruim)
	}
}

func TestBootRefusesAStandaloneInstallWithMoreThanOneTenant(t *testing.T) {
	dir := t.TempDir()
	rt, err := Boot(context.Background(), testConfig(dir), quiet())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('outro', 'outro', 'Outro', 'active', ?)`, db.Now()); err != nil {
		t.Fatal(err)
	}
	_ = rt.Close()
	if _, err := Boot(context.Background(), testConfig(dir), quiet()); err == nil {
		t.Fatal("standalone com dois tenants deveria recusar")
	}
}

func TestBootRefusesAModeThatContradictsTheStoredOne(t *testing.T) {
	dir := t.TempDir()
	rt, err := Boot(context.Background(), testConfig(dir), quiet())
	if err != nil {
		t.Fatal(err)
	}
	_ = rt.Close()
	cfg := testConfig(dir)
	cfg.Mode = config.ModeMultiTenant
	if _, err := Boot(context.Background(), cfg, quiet()); !errors.Is(err, ErrModeConflict) {
		t.Fatalf("erro = %v", err)
	}
}

func TestRefreshMakesATenantCreatedByAnotherProcessVisible(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Mode = config.ModeMultiTenant
	cfg.TenantDomain = "acme.com"
	cfg.PublicURL = "https://central.acme.com"
	rt, err := Boot(context.Background(), cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if c, _ := rt.Hosts.Classify("novo.acme.com"); c != ClassUnknown {
		t.Fatalf("antes: %v", c)
	}
	// outro processo grava o tenant e o endereço no platform.db
	if _, err := rt.Plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at, legacy_sessions) VALUES ('novo', 'novo', 'Novo', 'active', ?, 1)`, db.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Plat.Write.Exec(`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES ('novo.acme.com', 'novo', 'primary', ?)`, db.Now()); err != nil {
		t.Fatal(err)
	}
	if err := rt.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c, ref := rt.Hosts.Classify("novo.acme.com"); c != ClassTenant || ref.ID != "novo" {
		t.Errorf("depois: %v %+v", c, ref)
	}
	if got := len(rt.HookKeys(orgctx.With(context.Background(), "novo"))); got != 2 {
		t.Errorf("o tenant vindo de uma instalação antiga aceita a chave dele e a antiga nos webhooks: %d chaves", got)
	}
	if rt.PublicURL(orgctx.With(context.Background(), "novo")) != "https://novo.acme.com" {
		t.Errorf("endereço do tenant = %q", rt.PublicURL(orgctx.With(context.Background(), "novo")))
	}
}
