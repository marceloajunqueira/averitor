package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/tenantexport"
)

type importEnv struct {
	dir  string // DATA_DIR do destino
	plat *db.DB
	pool *db.Pool
	kr   *secrets.Keyring
	im   *tenantexport.Importer
}

func newImportEnv(t *testing.T) *importEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 8})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	kr, err := secrets.NewKeyring(bytes.Repeat([]byte{0x77}, 32))
	if err != nil {
		t.Fatal(err)
	}
	hosts := platform.NewHostIndex(plat, "central.exemplo.com")
	return &importEnv{dir: dir, plat: plat, pool: pool, kr: kr, im: &tenantexport.Importer{
		Plat: plat, Pool: pool, Keyring: kr, Hosts: hosts, Domain: "exemplo.com", DataDir: dir,
		Slugs: &platform.Slugs{DB: plat, CentralHost: "central.exemplo.com"},
		Audit: &platform.Audit{DB: plat},
	}}
}

// seedSource monta uma instalação standalone (forma anterior à 004) com pastas de trabalho de verdade.
func seedSource(t *testing.T, key byte) legacyfixture.Install {
	t.Helper()
	dir := t.TempDir()
	inst := legacyfixture.Build(t, dir, bytes.Repeat([]byte{key}, 32))
	for i, app := range inst.AppIDs {
		root := filepath.Join(dir, "workspaces", app)
		must(t, os.MkdirAll(filepath.Join(root, "src", "vazia"), 0o750))
		must(t, os.WriteFile(filepath.Join(root, "src", "main.go"), []byte(strings.Repeat("x", 1000+i)), 0o640))
		must(t, os.WriteFile(filepath.Join(root, "sem-commit.txt"), []byte("rascunho"), 0o600))
		must(t, os.WriteFile(filepath.Join(root, "run.sh"), []byte("#!/bin/sh\n"), 0o750))
		must(t, os.Symlink("src/main.go", filepath.Join(root, "atalho")))
	}
	return inst
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// treeHash resume uma pasta (nomes, modos, tamanhos e conteúdos) para provar que ela não foi tocada.
func treeHash(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	var paths []string
	must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	}))
	sort.Strings(paths)
	for _, p := range paths {
		info, err := os.Lstat(p)
		must(t, err)
		h.Write([]byte(p + "|" + info.Mode().String() + "|"))
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			must(t, err)
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func countRows(t *testing.T, d *db.DB, ctx context.Context, table string) int {
	t.Helper()
	var n int
	must(t, d.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+table).Scan(&n))
	return n
}

func TestImportInstallationKeepsDataSecretsAndWorkspacesAndNeverTouchesTheSource(t *testing.T) {
	ctx := context.Background()
	e := newImportEnv(t)
	src := seedSource(t, 0x11)
	before := treeHash(t, src.Dir)

	rep, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "Filial-A"})
	if err != nil {
		t.Fatal(err)
	}
	if after := treeHash(t, src.Dir); after != before {
		t.Fatal("a origem foi alterada pela importação")
	}
	if rep.TenantID != src.OrgID || rep.Host != "filial-a.exemplo.com" || len(rep.ResecretNeeded) != 0 || rep.Resealed < 3 {
		t.Fatalf("relatório = %+v", rep)
	}

	tctx := orgctx.With(ctx, src.OrgID)
	d := e.pool.DB()
	for table, want := range map[string]int{"users": src.Users, "apps": len(src.AppIDs), "areas": 2, "workspaces": 3, "connections": 2, "ai_keys": 1} {
		if got := countRows(t, d, tctx, table); got != want || rep.Counts[table] != want {
			t.Errorf("%s: importado=%d relatório=%d, esperado %d", table, got, rep.Counts[table], want)
		}
	}
	var state, host string
	must(t, e.plat.Read.QueryRow(`SELECT state FROM tenants WHERE id = ?`, src.OrgID).Scan(&state))
	must(t, e.plat.Read.QueryRow(`SELECT host FROM tenant_hosts WHERE tenant_id = ? AND kind = 'primary'`, src.OrgID).Scan(&host))
	if state != "active" || host != "filial-a.exemplo.com" {
		t.Errorf("tenant = %s %s", state, host)
	}
	if class, ref := e.im.Hosts.Classify("filial-a.exemplo.com"); class != platform.ClassTenant || ref.ID != src.OrgID {
		t.Errorf("host não indexado: %v %+v", class, ref)
	}

	// os segredos abrem com a chave do NOVO tenant e não abrem mais com a da origem (0 recadastros)
	var enc []byte
	must(t, d.Read.QueryRowContext(tctx, `SELECT api_key_enc FROM ai_keys WHERE id = ?`, src.AIKeyID).Scan(&enc))
	plain, err := e.kr.Tenant(src.OrgID, false).Open(ctx, enc)
	if err != nil || string(plain) != legacyfixture.Secret {
		t.Fatalf("chave de IA depois da importação: %q %v", plain, err)
	}
	srcKr, _ := secrets.NewKeyring(src.MasterKey)
	if _, err := srcKr.Tenant(src.OrgID, true).Open(ctx, enc); err == nil {
		t.Error("o segredo importado não deveria mais abrir só com a chave da origem")
	}
	var credEnc []byte
	must(t, d.Read.QueryRowContext(tctx, `SELECT credentials_enc FROM connections WHERE id = ?`, src.ConnID).Scan(&credEnc))
	if p, err := e.kr.Tenant(src.OrgID, false).Open(ctx, credEnc); err != nil || string(p) != "token-gitea-legado" {
		t.Errorf("credencial da conexão: %q %v", p, err)
	}

	// pastas de trabalho: mesma contagem e tamanho, links e modos preservados
	if len(rep.Workspaces) != 3 {
		t.Fatalf("workspaces = %+v", rep.Workspaces)
	}
	for _, w := range rep.Workspaces {
		if w.Files != 5 && w.Files != 4 {
			t.Errorf("app %s: %d arquivos", w.AppID, w.Files)
		}
		from, to := filepath.Join(src.Dir, "workspaces", w.AppID), filepath.Join(e.dir, "workspaces", w.AppID)
		if treeHash(t, to) == "" || relTreeHash(t, from) != relTreeHash(t, to) {
			t.Errorf("a cópia do app %s difere da origem", w.AppID)
		}
		if target, err := os.Readlink(filepath.Join(to, "atalho")); err != nil || target != "src/main.go" {
			t.Errorf("link simbólico: %q %v", target, err)
		}
	}
	// sessões herdadas não valem no novo endereço
	if n := countRows(t, d, tctx, "sessions"); n != 0 {
		t.Errorf("sessões = %d", n)
	}

	// repetir não duplica nada
	if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "filial-a"}); !errors.Is(err, tenantexport.ErrAlreadyImported) {
		t.Errorf("repetir = %v", err)
	}
}

// relTreeHash é como treeHash, mas com caminhos relativos (a origem e o destino ficam em pastas diferentes).
func relTreeHash(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	var paths []string
	must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	}))
	sort.Strings(paths)
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		info, err := os.Lstat(p)
		must(t, err)
		h.Write([]byte(rel + "|" + info.Mode().String() + "|"))
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			must(t, err)
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestImportTwoInstallationsWithDifferentKeysSideBySide(t *testing.T) {
	ctx := context.Background()
	e := newImportEnv(t)
	a, b := seedSource(t, 0x11), seedSource(t, 0x22)
	// a segunda origem já foi atualizada para o formato da spec 004 (platform.db + tenants/<id>/tenant.db)
	if _, err := platformdb.MigrateLegacy(ctx, platformdb.LegacyOptions{DataDir: b.Dir, PublicURL: "https://b.exemplo.com"}); err != nil {
		t.Fatal(err)
	}
	beforeB := treeHash(t, b.Dir)

	if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: a.Dir, SourceMasterKey: a.MasterKey, Slug: "empresa-a"}); err != nil {
		t.Fatal(err)
	}
	rep, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: b.Dir, SourceMasterKey: b.MasterKey, Slug: "empresa-b"})
	if err != nil {
		t.Fatal(err)
	}
	if treeHash(t, b.Dir) != beforeB {
		t.Error("a origem B foi alterada")
	}
	if len(rep.ResecretNeeded) != 0 {
		t.Errorf("0 recadastros esperados: %+v", rep.ResecretNeeded)
	}
	// cada tenant só abre os próprios segredos
	for _, c := range []struct {
		inst  legacyfixture.Install
		other legacyfixture.Install
	}{{a, b}, {b, a}} {
		var enc []byte
		must(t, e.pool.With(ctx, c.inst.OrgID, func(cx context.Context) error {
			return e.pool.DB().Read.QueryRowContext(cx, `SELECT api_key_enc FROM ai_keys`).Scan(&enc)
		}))
		if p, err := e.kr.Tenant(c.inst.OrgID, false).Open(ctx, enc); err != nil || string(p) != legacyfixture.Secret {
			t.Errorf("tenant %s: %q %v", c.inst.OrgID, p, err)
		}
		if _, err := e.kr.Tenant(c.other.OrgID, false).Open(ctx, enc); err == nil {
			t.Error("a chave de um tenant não pode abrir o segredo do outro")
		}
	}
	if n := countRows(t, e.plat, ctx, "tenants"); n != 2 {
		t.Errorf("tenants = %d", n)
	}
}

func TestImportWithoutTheSourceKeyListsSecretsToReenter(t *testing.T) {
	ctx := context.Background()
	e := newImportEnv(t)
	src := seedSource(t, 0x33)
	rep, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, Slug: "sem-chave"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Resealed != 0 || len(rep.ResecretNeeded) < 3 {
		t.Fatalf("relatório = %+v", rep)
	}
	var empty, nullCred int
	must(t, e.pool.With(ctx, src.OrgID, func(cx context.Context) error {
		d := e.pool.DB()
		_ = d.Read.QueryRowContext(cx, `SELECT COUNT(1) FROM ai_keys WHERE length(api_key_enc) = 0`).Scan(&empty)
		return d.Read.QueryRowContext(cx, `SELECT COUNT(1) FROM connections WHERE credentials_enc IS NULL`).Scan(&nullCred)
	}))
	if empty != 1 || nullCred != 2 {
		t.Errorf("segredos zerados: ai=%d conexões=%d", empty, nullCred)
	}
}

func TestImportRefusesBeforeWritingAnything(t *testing.T) {
	ctx := context.Background()
	e := newImportEnv(t)
	good := func(t *testing.T) legacyfixture.Install { return seedSource(t, 0x44) }
	assertClean := func(t *testing.T, src legacyfixture.Install) {
		t.Helper()
		if n := countRows(t, e.plat, ctx, "tenants"); n != 0 {
			t.Errorf("recusa não pode deixar tenant: %d", n)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "tenants")); !os.IsNotExist(err) {
			t.Error("recusa não pode criar a pasta tenants")
		}
		if _, err := os.Stat(filepath.Join(e.dir, "workspaces")); !os.IsNotExist(err) {
			t.Error("recusa não pode copiar pastas")
		}
	}

	t.Run("sem banco", func(t *testing.T) {
		_, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: t.TempDir(), Slug: "x1x"})
		if !errors.Is(err, tenantexport.ErrSourceMissing) {
			t.Fatal(err)
		}
	})
	t.Run("slug em uso ou reservado", func(t *testing.T) {
		src := good(t)
		for slug, want := range map[string]error{"www": platform.ErrSlugReserved, "ab": platform.ErrSlugInvalid} {
			if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, Slug: slug}); !errors.Is(err, want) {
				t.Errorf("%s: %v", slug, err)
			}
		}
		assertClean(t, src)
	})
	t.Run("ambiente da origem ligado", func(t *testing.T) {
		src := good(t)
		d, err := db.Open(ctx, src.DBPath)
		must(t, err)
		_, err = d.Write.Exec(`UPDATE workspaces SET state = 'running' WHERE app_id = ?`, src.AppIDs[0])
		must(t, err)
		must(t, d.Close())
		if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "ligada"}); !errors.Is(err, tenantexport.ErrSourceRunning) {
			t.Fatal(err)
		}
		assertClean(t, src)
	})
	t.Run("esquema da origem mais novo", func(t *testing.T) {
		src := good(t)
		d, err := db.Open(ctx, src.DBPath)
		must(t, err)
		_, err = d.Write.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES ('9999_do_futuro.sql', 'x')`)
		must(t, err)
		must(t, d.Close())
		if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, Slug: "futuro"}); !errors.Is(err, tenantexport.ErrSourceNewer) {
			t.Fatal(err)
		}
		assertClean(t, src)
	})
	t.Run("pasta ilegível", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("como root nenhum arquivo é ilegível")
		}
		src := good(t)
		bad := filepath.Join(src.Dir, "workspaces", src.AppIDs[0], "segredo.txt")
		must(t, os.WriteFile(bad, []byte("x"), 0o000))
		if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, Slug: "ilegivel"}); !errors.Is(err, tenantexport.ErrSourceUnreadable) {
			t.Fatal(err)
		}
		assertClean(t, src)
	})
	t.Run("id de app igual ao de outro tenant", func(t *testing.T) {
		src := good(t)
		other := seedSource(t, 0x55)
		_, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: other.Dir, SourceMasterKey: other.MasterKey, Slug: "outra-empresa"})
		must(t, err)
		// força a colisão: o app da origem nova passa a ter o id de um app já importado
		d, err := db.Open(ctx, src.DBPath)
		must(t, err)
		_, err = d.Write.Exec(`PRAGMA foreign_keys = OFF`)
		must(t, err)
		_, err = d.Write.Exec(`UPDATE apps SET id = ? WHERE id = ?`, other.AppIDs[0], src.AppIDs[0])
		must(t, err)
		_, err = d.Write.Exec(`UPDATE workspaces SET app_id = ? WHERE app_id = ?`, other.AppIDs[0], src.AppIDs[0])
		must(t, err)
		must(t, d.Close())
		if _, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, Slug: "colide"}); !errors.Is(err, tenantexport.ErrAppIDCollision) {
			t.Fatal(err)
		}
		var n int
		must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants WHERE slug = 'colide'`).Scan(&n))
		if n != 0 {
			t.Error("a colisão não pode deixar tenant")
		}
	})
}

func TestImportDryRunWritesNothing(t *testing.T) {
	ctx := context.Background()
	e := newImportEnv(t)
	src := seedSource(t, 0x66)
	before := treeHash(t, src.Dir)
	rep, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "ensaio", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.DryRun || rep.Resealed < 3 || len(rep.ResecretNeeded) != 0 || rep.Counts["apps"] != 3 || len(rep.Workspaces) != 3 {
		t.Errorf("relatório = %+v", rep)
	}
	if n := countRows(t, e.plat, ctx, "tenants"); n != 0 {
		t.Errorf("DryRun criou tenant: %d", n)
	}
	for _, p := range []string{"tenants", "workspaces"} {
		if _, err := os.Stat(filepath.Join(e.dir, p)); !os.IsNotExist(err) {
			t.Errorf("DryRun criou %s", p)
		}
	}
	if treeHash(t, src.Dir) != before {
		t.Error("a origem mudou")
	}
}

func TestImportResumesAfterAnInterruptionAtEveryStep(t *testing.T) {
	for _, stop := range []string{"register", "copy", "verify", "migrate", "reseal", "workspaces"} {
		t.Run(stop, func(t *testing.T) {
			ctx := context.Background()
			e := newImportEnv(t)
			src := seedSource(t, 0x77)
			before := treeHash(t, src.Dir)
			boom := errors.New("queda simulada")
			_, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "retomada",
				Step: func(s string) error {
					if s == stop {
						return boom
					}
					return nil
				}})
			if !errors.Is(err, boom) {
				t.Fatalf("a queda deveria interromper: %v", err)
			}
			e.pool.Forget(src.OrgID)
			rep, err := e.im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: src.Dir, SourceMasterKey: src.MasterKey, Slug: "retomada"})
			if err != nil {
				t.Fatalf("retomar: %v", err)
			}
			if len(rep.ResecretNeeded) != 0 || rep.Resealed < 3 {
				t.Errorf("relatório depois de retomar = %+v", rep)
			}
			var n int
			must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM tenants`).Scan(&n))
			var hosts int
			must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM tenant_hosts`).Scan(&hosts))
			if n != 1 || hosts != 1 {
				t.Errorf("tenants=%d hosts=%d (sem duplicar)", n, hosts)
			}
			var enc []byte
			must(t, e.pool.With(ctx, src.OrgID, func(cx context.Context) error {
				return e.pool.DB().Read.QueryRowContext(cx, `SELECT api_key_enc FROM ai_keys`).Scan(&enc)
			}))
			if p, err := e.kr.Tenant(src.OrgID, false).Open(ctx, enc); err != nil || string(p) != legacyfixture.Secret {
				t.Errorf("segredo depois de retomar: %q %v", p, err)
			}
			if treeHash(t, src.Dir) != before {
				t.Error("a origem mudou")
			}
		})
	}
}
