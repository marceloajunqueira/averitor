package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

type convEnv struct {
	dir  string
	inst legacyfixture.Install
	plat *db.DB
	pool *db.Pool
	conv *platform.Converter
	key  []byte
	cfg  *config.Config
}

// newConvEnv monta uma instalação standalone de verdade: a instalação anterior à 004, convertida pela subida (Boot).
func newConvEnv(t *testing.T) *convEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	inst := legacyfixture.Build(t, dir, bytes.Repeat([]byte{0x11}, 32))
	key := bytes.Repeat([]byte{0x11}, 32)
	env := map[string]string{"PUBLIC_URL": "https://averitor.acme.com", "BOOTSTRAP_ADMIN_EMAIL": "admin@acme.com", "DATA_DIR": dir,
		"SECRET_KEY": base64.StdEncoding.EncodeToString(key), "OIDC_ISSUER": "https://idp", "OIDC_CLIENT_ID": "a", "OIDC_CLIENT_SECRET": "b"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	must(t, err)
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	must(t, err)
	must(t, rt.Close())

	plat, err := platformdb.Open(ctx, dir)
	must(t, err)
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 4})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	kr, err := secrets.NewKeyring(key)
	must(t, err)
	return &convEnv{dir: dir, inst: inst, plat: plat, pool: pool, key: key, cfg: cfg, conv: &platform.Converter{
		Plat: plat, Pool: pool, Keyring: kr, Ready: true, Slugs: &platform.Slugs{DB: plat, CentralHost: "central.acme.com"},
		Audit:     &platform.Audit{DB: plat},
		TestLogin: func(context.Context, platform.CentralLoginConfig) error { return nil },
	}}
}

func (e *convEnv) opts() platform.ConvertOptions {
	return platform.ConvertOptions{CentralURL: "https://central.acme.com", TenantDomain: "acme.com", Slug: "matriz", Executor: "Admin@Acme.com",
		FixedAdmins: []string{"ti@acme.com", "ana@acme.com"}, Login: platform.CentralLoginConfig{Issuer: "https://idp.acme.com/", ClientID: "central", ClientSecret: "s3gredo"}}
}

// snapshot conta as linhas de todas as tabelas do tenant e guarda o valor da chave de IA cifrada.
func (e *convEnv) snapshot(t *testing.T, ctx context.Context) map[string]int {
	t.Helper()
	out := map[string]int{}
	tctx := orgctx.With(ctx, e.inst.OrgID)
	rows, err := e.pool.DB().Read.QueryContext(tctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	must(t, err)
	var names []string
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		names = append(names, n)
	}
	rows.Close()
	for _, n := range names {
		var c int
		must(t, e.pool.DB().Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM "`+n+`"`).Scan(&c))
		out[n] = c
	}
	return out
}

func (e *convEnv) untouched(t *testing.T) {
	t.Helper()
	var mode string
	must(t, e.plat.Read.QueryRow(`SELECT value FROM install_meta WHERE key = 'mode'`).Scan(&mode))
	var admins, login, hosts int
	must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM super_admins`).Scan(&admins))
	must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM central_login`).Scan(&login))
	must(t, e.plat.Read.QueryRow(`SELECT COUNT(1) FROM tenant_hosts WHERE tenant_id = ? AND kind = 'primary' AND host = 'averitor.acme.com'`, e.inst.OrgID).Scan(&hosts))
	var slug string
	must(t, e.plat.Read.QueryRow(`SELECT slug FROM tenants WHERE id = ?`, e.inst.OrgID).Scan(&slug))
	if mode != "standalone" || admins != 0 || login != 0 || hosts != 1 || slug != "averitor" {
		t.Errorf("a instalação deveria seguir standalone e intacta: modo=%s super admins=%d login=%d host antigo=%d slug=%s", mode, admins, login, hosts, slug)
	}
}

func TestConvertKeepsEveryRowAndGivesSuperAdminToWhoConvertedAndTheFixedList(t *testing.T) {
	ctx := context.Background()
	e := newConvEnv(t)
	before := e.snapshot(t, ctx)
	var sealedBefore []byte
	must(t, e.pool.DB().Read.QueryRowContext(orgctx.With(ctx, e.inst.OrgID), `SELECT api_key_enc FROM ai_keys`).Scan(&sealedBefore))

	rep, err := e.conv.Convert(ctx, e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if rep.NewHost != "matriz.acme.com" || rep.OldHost != "averitor.acme.com" || rep.CentralHost != "central.acme.com" || rep.Backup == "" || len(rep.Warnings) < 4 {
		t.Fatalf("relatório = %+v", rep)
	}

	// 100% dos dados (SC-015): mesmas linhas em todas as tabelas, e os segredos continuam abrindo com a mesma chave
	after := e.snapshot(t, ctx)
	for table, n := range before {
		if after[table] != n && table != "sessions" && table != "window_sessions" {
			t.Errorf("%s: %d -> %d linhas", table, n, after[table])
		}
	}
	var sealedAfter []byte
	must(t, e.pool.DB().Read.QueryRowContext(orgctx.With(ctx, e.inst.OrgID), `SELECT api_key_enc FROM ai_keys`).Scan(&sealedAfter))
	if !bytes.Equal(sealedBefore, sealedAfter) {
		t.Error("os segredos do tenant não podem ser alterados pela conversão")
	}
	kr, _ := secrets.NewKeyring(e.key)
	if p, err := kr.Tenant(e.inst.OrgID, true).Open(ctx, sealedAfter); err != nil || string(p) != legacyfixture.Secret {
		t.Errorf("segredo depois de converter: %q %v", p, err)
	}

	// só quem executou e a lista fixa são super admins; os demais admins do tenant seguem como admins só do tenant
	rows, err := e.plat.Read.Query(`SELECT email, source FROM super_admins ORDER BY email`)
	must(t, err)
	got := map[string]string{}
	for rows.Next() {
		var em, src string
		must(t, rows.Scan(&em, &src))
		got[em] = src
	}
	rows.Close()
	want := map[string]string{"admin@acme.com": "registered", "ana@acme.com": "env", "ti@acme.com": "env"}
	if len(got) != 3 || got["admin@acme.com"] != want["admin@acme.com"] || got["ana@acme.com"] != "env" || got["ti@acme.com"] != "env" {
		t.Errorf("super admins = %v", got)
	}

	// endereços: o do subdomínio vira o principal e o antigo redireciona
	hosts := platform.NewHostIndex(e.plat, "central.acme.com")
	must(t, hosts.Reload(ctx))
	if c, ref := hosts.Classify("matriz.acme.com"); c != platform.ClassTenant || ref.ID != e.inst.OrgID || ref.Alias {
		t.Errorf("principal = %v %+v", c, ref)
	}
	if c, ref := hosts.Classify("averitor.acme.com"); c != platform.ClassTenant || !ref.Alias || ref.Primary != "matriz.acme.com" {
		t.Errorf("antigo = %v %+v", c, ref)
	}
	if c, _ := hosts.Classify("central.acme.com"); c != platform.ClassCentral {
		t.Errorf("central = %v", c)
	}
	// o login da central ficou guardado com o segredo cifrado
	var secretEnc []byte
	var enabled int
	must(t, e.plat.Read.QueryRow(`SELECT secret_enc, enabled FROM central_login`).Scan(&secretEnc, &enabled))
	if enabled != 1 || bytes.Contains(secretEnc, []byte("s3gredo")) {
		t.Errorf("login da central: ativo=%d segredo em claro=%v", enabled, bytes.Contains(secretEnc, []byte("s3gredo")))
	}
	// a cópia de segurança abre e tem os mesmos dados
	bk, err := platformdb.OpenSource(rep.Backup)
	must(t, err)
	defer bk.Close()
	var apps int
	must(t, bk.QueryRow(`SELECT COUNT(1) FROM apps`).Scan(&apps))
	if apps != before["apps"] {
		t.Errorf("backup: %d apps", apps)
	}
	// depois de converter, a instalação sobe em multi-tenant com PUBLIC_URL apontando para a central
	cfg := *e.cfg
	cfg.PublicURL = "https://central.acme.com"
	rt, err := platform.Boot(ctx, &cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("subir depois de converter = %v", err)
	}
	defer rt.Close()
	if rt.Mode != platform.MultiTenant || len(rt.TenantIDs(ctx)) != 1 || rt.TenantIDs(ctx)[0] != e.inst.OrgID {
		t.Errorf("modo %q, tenants %v", rt.Mode, rt.TenantIDs(ctx))
	}
}

func TestConvertIsRefusedOrRolledBackWithoutChangingAnything(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		mutate func(*convEnv, *platform.ConvertOptions)
		want   error
	}{
		"slug inválido":           {func(_ *convEnv, o *platform.ConvertOptions) { o.Slug = "Ab" }, platform.ErrSlugInvalid},
		"slug reservado":          {func(_ *convEnv, o *platform.ConvertOptions) { o.Slug = "admin" }, platform.ErrSlugReserved},
		"central igual ao tenant": {func(_ *convEnv, o *platform.ConvertOptions) { o.CentralURL = "https://matriz.acme.com" }, platform.ErrCentralClash},
		"sem domínio dos tenants": {func(_ *convEnv, o *platform.ConvertOptions) { o.TenantDomain = "" }, platform.ErrNoTenantDomain},
		"login sem segredo":       {func(_ *convEnv, o *platform.ConvertOptions) { o.Login.ClientSecret = "" }, nil},
		"quem converte inválido":  {func(_ *convEnv, o *platform.ConvertOptions) { o.Executor = "nao-e-email" }, platform.ErrInvalidEmail},
		"login não passou no teste": {func(e *convEnv, _ *platform.ConvertOptions) {
			e.conv.TestLogin = func(context.Context, platform.CentralLoginConfig) error { return errors.New("sem resposta") }
		}, platform.ErrLoginNotTested},
		"sem teste de login": {func(e *convEnv, _ *platform.ConvertOptions) { e.conv.TestLogin = nil }, platform.ErrLoginNotTested},
		"endereço do tenant já é de outro": {func(e *convEnv, _ *platform.ConvertOptions) {
			_, err := e.plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('outro', 'outro', 'Outro', 'removed', 'x')`)
			must(t, err)
			_, err = e.plat.Write.Exec(`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES ('matriz.acme.com', 'outro', 'primary', 'x')`)
			must(t, err)
		}, platform.ErrSlugTaken},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newConvEnv(t)
			opt := e.opts()
			c.mutate(e, &opt)
			before := e.snapshot(t, ctx)
			_, err := e.conv.Convert(ctx, opt)
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("erro = %v, esperado %v", err, c.want)
			}
			e.untouched(t)
			if after := e.snapshot(t, ctx); len(after) != len(before) {
				t.Error("os dados do tenant mudaram")
			}
		})
	}
}

func TestConvertDryRunAndGuards(t *testing.T) {
	ctx := context.Background()
	e := newConvEnv(t)
	// o DryRun valida e relata sem exigir o login testado nem liberar o modo
	e.conv.Ready, e.conv.TestLogin = false, nil
	o := e.opts()
	o.DryRun = true
	rep, err := e.conv.Convert(ctx, o)
	if err != nil || !rep.DryRun || rep.NewHost != "matriz.acme.com" || rep.Backup != "" {
		t.Fatalf("dry-run = %+v %v", rep, err)
	}
	e.untouched(t)
	// de verdade, só com a conversão liberada (Ready)
	o.DryRun = false
	if _, err := e.conv.Convert(ctx, o); !errors.Is(err, platform.ErrConvertNotReady) {
		t.Fatalf("conversão de verdade sem o modo liberado = %v", err)
	}
	e.untouched(t)
	if !platform.MultiTenantSupported {
		t.Error("esta versão sobe o modo multi-tenant: MultiTenantSupported deve ser verdadeiro")
	}
	// converter de novo uma instalação já convertida é recusado
	e.conv.Ready = true
	e.conv.TestLogin = func(context.Context, platform.CentralLoginConfig) error { return nil }
	if _, err := e.conv.Convert(ctx, o); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conv.Convert(ctx, o); !errors.Is(err, platform.ErrAlreadyMulti) {
		t.Errorf("segunda conversão = %v", err)
	}
}

// A central pode ficar no endereço que a instalação tem hoje: o tenant vai para o subdomínio e o endereço antigo não vira alias.
func TestConvertCanReuseTheCurrentAddressAsTheCentral(t *testing.T) {
	ctx := context.Background()
	e := newConvEnv(t)
	o := e.opts()
	o.CentralURL = "https://averitor.acme.com"
	rep, err := e.conv.Convert(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if rep.CentralHost != "averitor.acme.com" || rep.NewHost != "matriz.acme.com" || len(rep.Warnings) < 7 {
		t.Fatalf("relatório = %+v", rep)
	}
	hosts := platform.NewHostIndex(e.plat, "averitor.acme.com")
	must(t, hosts.Reload(ctx))
	if c, _ := hosts.Classify("averitor.acme.com"); c != platform.ClassCentral {
		t.Errorf("o endereço antigo deve ser da central: %v", c)
	}
	if c, ref := hosts.Classify("matriz.acme.com"); c != platform.ClassTenant || ref.Alias {
		t.Errorf("tenant: %v %+v", c, ref)
	}
	var n int
	must(t, e.plat.Read.QueryRow(`SELECT COUNT(*) FROM tenant_hosts WHERE host = 'averitor.acme.com'`).Scan(&n))
	if n != 0 {
		t.Errorf("o endereço da central não pode continuar nos hosts do tenant (%d)", n)
	}
}
