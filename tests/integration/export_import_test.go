package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/tenantexport"
)

// exportedPackage importa uma instalação de origem como tenant de um multi-tenant e exporta esse tenant.
func exportedPackage(t *testing.T) ([]byte, legacyfixture.Install, *importEnv) {
	t.Helper()
	ctx := context.Background()
	e := newImportEnv(t)
	src := seedSource(t, 0x31)
	if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "acme"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := tenantexport.Export(ctx, e.pool, src.OrgID, "acme", &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), src, e
}

type pkgFiles struct {
	man tenantexport.Manifest
	db  []byte
}

func readPkg(t *testing.T, b []byte) (pkgFiles, []string) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	must(t, err)
	tr := tar.NewReader(gz)
	var p pkgFiles
	var names []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		must(t, err)
		names = append(names, h.Name)
		body, err := io.ReadAll(tr)
		must(t, err)
		if h.Name == "manifest.json" {
			must(t, json.Unmarshal(body, &p.man))
		} else {
			p.db = body
		}
	}
	return p, names
}

func writePkg(t *testing.T, p pkgFiles, extra ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	man, _ := json.Marshal(p.man)
	add := func(name string, body []byte) {
		must(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}))
		_, err := tw.Write(body)
		must(t, err)
	}
	add("manifest.json", man)
	add("tenant.db", p.db)
	for _, n := range extra {
		add(n, []byte("x"))
	}
	must(t, tw.Close())
	must(t, gz.Close())
	return buf.Bytes()
}

type standalone struct {
	dir  string
	plat *db.DB
	pool *db.Pool
	pi   *tenantexport.PackageImporter
}

func newStandalone(t *testing.T) *standalone {
	t.Helper()
	dir := t.TempDir()
	plat, err := platformdb.Open(context.Background(), dir)
	must(t, err)
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 4})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	return &standalone{dir: dir, plat: plat, pool: pool, pi: &tenantexport.PackageImporter{Plat: plat, Pool: pool, DataDir: dir, PublicURL: "https://averitor.nova.com"}}
}

func TestExportHasNoSecretsAndImportRebuildsATenantThatBoots(t *testing.T) {
	ctx := context.Background()
	pkg, src, e := exportedPackage(t)

	p, names := readPkg(t, pkg)
	if len(names) != 2 || p.man.Format != 1 || p.man.Tenant.ID != src.OrgID || p.man.Tenant.Slug != "acme" || p.man.Workspaces {
		t.Fatalf("pacote = %v %+v", names, p.man)
	}
	for _, secret := range []string{legacyfixture.Secret, "token-gitea-legado", "token-coolify-legado"} {
		if bytes.Contains(p.db, []byte(secret)) || bytes.Contains(pkg, []byte(secret)) {
			t.Fatalf("o pacote contém o segredo %q", secret)
		}
	}
	if len(p.man.Secrets) < 3 {
		t.Errorf("o manifesto deve listar os segredos zerados: %v", p.man.Secrets)
	}
	// exportar não altera o tenant de origem: o segredo continua abrindo
	var enc []byte
	must(t, e.pool.With(ctx, src.OrgID, func(c context.Context) error {
		return e.pool.DB().Read.QueryRowContext(c, `SELECT api_key_enc FROM ai_keys`).Scan(&enc)
	}))
	if pl, err := e.kr.Tenant(src.OrgID, false).Open(ctx, enc); err != nil || string(pl) != legacyfixture.Secret {
		t.Fatalf("o tenant exportado foi alterado: %q %v", pl, err)
	}

	// importa numa instalação standalone nova
	dst := newStandalone(t)
	rep, err := dst.pi.Import(ctx, bytes.NewReader(pkg))
	if err != nil {
		t.Fatal(err)
	}
	if rep.TenantID != src.OrgID || rep.Slug != "averitor" || rep.Host != "averitor.nova.com" || len(rep.ResecretNeeded) != len(p.man.Secrets) {
		t.Fatalf("relatório = %+v", rep)
	}
	for table, want := range map[string]int{"users": src.Users, "apps": 3, "areas": 2, "workspaces": 3, "connections": 2, "ai_keys": 1} {
		if rep.Counts[table] != want {
			t.Errorf("%s = %d, esperado %d", table, rep.Counts[table], want)
		}
	}

	// a instalação sobe de verdade com o tenant importado, no modo standalone
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	env := map[string]string{"PUBLIC_URL": "https://averitor.nova.com", "BOOTSTRAP_ADMIN_EMAIL": "admin@acme.com", "DATA_DIR": dst.dir, "SECRET_KEY": key,
		"OIDC_ISSUER": "https://idp", "OIDC_CLIENT_ID": "a", "OIDC_CLIENT_SECRET": "b"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	must(t, err)
	must(t, dst.pool.Close())
	must(t, dst.plat.Close())
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("subir com o tenant importado: %v", err)
	}
	defer rt.Close()
	if rt.Mode != platform.Standalone || rt.TenantID != src.OrgID {
		t.Fatalf("boot = %s %s", rt.Mode, rt.TenantID)
	}
	var users, blanks, sessions int
	tctx := orgctx.With(ctx, src.OrgID)
	must(t, rt.DB.Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM users`).Scan(&users))
	must(t, rt.DB.Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM ai_keys WHERE length(api_key_enc) = 0`).Scan(&blanks))
	must(t, rt.DB.Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM sessions`).Scan(&sessions))
	if users != src.Users || blanks != 1 || sessions != 0 {
		t.Errorf("usuários=%d chaves zeradas=%d sessões=%d", users, blanks, sessions)
	}
	var states int
	must(t, rt.DB.Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM workspaces WHERE state != 'stopped'`).Scan(&states))
	if states != 0 {
		t.Errorf("ambientes ligados no pacote: %d", states)
	}
}

func TestImportReplacesTheEmptyTenantOfAFreshInstallButNotOneWithData(t *testing.T) {
	ctx := context.Background()
	pkg, src, _ := exportedPackage(t)

	// primeiro boot de uma instalação nova cria um tenant vazio; o pacote o substitui
	fresh := t.TempDir()
	env := map[string]string{"PUBLIC_URL": "https://averitor.nova.com", "BOOTSTRAP_ADMIN_EMAIL": "admin@acme.com", "DATA_DIR": fresh,
		"SECRET_KEY": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)), "OIDC_ISSUER": "https://idp", "OIDC_CLIENT_ID": "a", "OIDC_CLIENT_SECRET": "b"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	must(t, err)
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	must(t, err)
	emptyID := rt.TenantID
	pi := &tenantexport.PackageImporter{Plat: rt.Plat, Pool: rt.Pool, DataDir: fresh, PublicURL: cfg.PublicURL}
	if _, err := pi.Import(ctx, bytes.NewReader(pkg)); err != nil {
		t.Fatal(err)
	}
	var n int
	must(t, rt.Plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants WHERE state != 'removed'`).Scan(&n))
	var gone int
	must(t, rt.Plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants WHERE id = ?`, emptyID).Scan(&gone))
	if n != 1 || gone != 0 || emptyID == src.OrgID {
		t.Errorf("tenants=%d vazio ainda existe=%d", n, gone)
	}
	if _, err := os.Stat(filepath.Join(fresh, "tenants", emptyID)); !os.IsNotExist(err) {
		t.Error("a pasta do tenant vazio deveria ter sumido")
	}
	// já com dados, um segundo pacote é recusado e nada muda
	if _, err := pi.Import(ctx, bytes.NewReader(pkg)); !errors.Is(err, tenantexport.ErrNotEmpty) {
		t.Errorf("segunda importação = %v", err)
	}
	rt.Close()
}

func TestImportRefusesBadPackagesWithoutChangingAnything(t *testing.T) {
	ctx := context.Background()
	pkg, _, _ := exportedPackage(t)
	good, _ := readPkg(t, pkg)

	cases := map[string]struct {
		data []byte
		want error
	}{
		"não é gzip":        {[]byte("isto não é um pacote"), tenantexport.ErrBadPackage},
		"truncado":          {pkg[:len(pkg)/2], tenantexport.ErrBadPackage},
		"hash não confere":  {writePkg(t, pkgFiles{man: good.man, db: append(append([]byte{}, good.db...), 0)}), tenantexport.ErrPackageChecksum},
		"arquivo extra":     {writePkg(t, good, "../fora.txt"), tenantexport.ErrBadPackage},
		"formato diferente": {writePkg(t, pkgFiles{man: func() tenantexport.Manifest { m := good.man; m.Format = 99; return m }(), db: good.db}), tenantexport.ErrPackageFormat},
		"esquema novo": {writePkg(t, pkgFiles{man: func() tenantexport.Manifest { m := good.man; m.SchemaVersion = "9999_do_futuro.sql"; return m }(), db: good.db}),
			tenantexport.ErrPackageNewer},
		"organização trocada": {writePkg(t, pkgFiles{man: func() tenantexport.Manifest { m := good.man; m.Tenant.ID = "outro"; return m }(), db: good.db}), tenantexport.ErrBadPackage},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dst := newStandalone(t)
			if _, err := dst.pi.Import(ctx, bytes.NewReader(c.data)); !errors.Is(err, c.want) {
				t.Fatalf("erro = %v, esperado %v", err, c.want)
			}
			var n int
			must(t, dst.plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants`).Scan(&n))
			if n != 0 {
				t.Errorf("a recusa deixou %d tenants", n)
			}
			if _, err := os.Stat(filepath.Join(dst.dir, "tenants")); !os.IsNotExist(err) {
				t.Error("a recusa não pode criar a pasta tenants")
			}
			left, _ := filepath.Glob(filepath.Join(dst.dir, ".import-*"))
			if len(left) != 0 {
				t.Errorf("sobrou pasta temporária: %v", left)
			}
		})
	}

	t.Run("instalação multi-tenant", func(t *testing.T) {
		dst := newStandalone(t)
		must(t, platform.SetMode(ctx, dst.plat, platform.MultiTenant))
		if _, err := dst.pi.Import(ctx, bytes.NewReader(pkg)); !errors.Is(err, tenantexport.ErrNotStandalone) {
			t.Errorf("erro = %v", err)
		}
	})
}
