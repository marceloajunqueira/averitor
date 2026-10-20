package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/tenantexport"
)

const tenantUsage = `uso:
  averitor tenant import-installation --source-data <pasta> --slug <slug> [--source-secret-key-file <arquivo>] [--no-copy-workspaces] [--dry-run] [--resync-webhooks]
  averitor tenant resync-webhooks --slug <slug>
  averitor tenant export --out <arquivo.tar.gz> [--slug <slug>]
  averitor tenant import <arquivo.tar.gz>

import-installation importa uma instalação standalone existente como tenant desta instalação (que precisa estar em modo multi-tenant). A pasta de
origem pode estar montada só para leitura e nunca é alterada. A chave mestra da origem é lida só de arquivo; sem ela, os
segredos vão para a lista de recadastro. Com --resync-webhooks (ou depois, com resync-webhooks), os webhooks de Git e os ganchos
de publicação dos apps são recriados com o endereço do tenant; os antigos não são apagados.`

// runTenant executa os comandos "averitor tenant ...", feitos para rodar com o servidor desta instalação parado ou no
// mesmo contêiner (o banco usa travas do SQLite).
func runTenant(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		return errors.New(tenantUsage)
	}
	switch args[0] {
	case "import-installation":
		return runImportInstallation(ctx, args[1:], out, getenv)
	case "resync-webhooks":
		return runResync(ctx, args[1:], out, getenv)
	case "export":
		return runExport(ctx, args[1:], out, getenv)
	case "import":
		return runImportPackage(ctx, args[1:], out, getenv)
	}
	return errors.New(tenantUsage)
}

// openMulti abre a plataforma desta instalação, que precisa estar em modo multi-tenant.
func openMulti(ctx context.Context, getenv func(string) string) (*config.Config, *db.DB, *secrets.Keyring, error) {
	cfg, err := config.Load(getenv)
	if err != nil {
		return nil, nil, nil, err
	}
	if cfg.TenantDomain == "" {
		return nil, nil, nil, platform.ErrNoTenantDomain
	}
	plat, err := platformdb.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, nil, nil, err
	}
	mode, err := platform.ResolveMode(ctx, plat, cfg.Mode)
	if err != nil {
		_ = plat.Close()
		return nil, nil, nil, err
	}
	if mode != platform.MultiTenant {
		_ = plat.Close()
		return nil, nil, nil, errors.New("esta instalação está em modo standalone; só uma instalação multi-tenant recebe tenants importados")
	}
	kr, err := secrets.NewKeyring(cfg.SecretKey)
	if err != nil {
		_ = plat.Close()
		return nil, nil, nil, err
	}
	return cfg, plat, kr, nil
}

func runResync(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("resync-webhooks", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	slug := fs.String("slug", "", "")
	if err := fs.Parse(args); err != nil || *slug == "" {
		return errors.New(tenantUsage)
	}
	cfg, plat, kr, err := openMulti(ctx, getenv)
	if err != nil {
		return err
	}
	defer plat.Close()
	pool := db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: 4})
	defer pool.Close()
	id, host, err := tenantBySlug(ctx, plat, *slug)
	if err != nil {
		return err
	}
	res, err := resyncWebhooks(ctx, cfg, plat, pool, kr, id, host)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func runImportInstallation(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("import-installation", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	srcDir := fs.String("source-data", "", "")
	slug := fs.String("slug", "", "")
	keyFile := fs.String("source-secret-key-file", "", "")
	noCopy := fs.Bool("no-copy-workspaces", false, "")
	dry := fs.Bool("dry-run", false, "")
	resync := fs.Bool("resync-webhooks", false, "")
	if err := fs.Parse(args); err != nil || *srcDir == "" || *slug == "" {
		return errors.New(tenantUsage)
	}
	var srcKey []byte
	if *keyFile != "" {
		raw, err := os.ReadFile(*keyFile)
		if err != nil {
			return fmt.Errorf("ler o arquivo da chave da origem: %w", err)
		}
		if srcKey, err = config.DecodeKey(strings.TrimSpace(string(raw))); err != nil {
			return fmt.Errorf("chave da origem: %w", err)
		}
	}
	cfg, plat, kr, err := openMulti(ctx, getenv)
	if err != nil {
		return err
	}
	defer plat.Close()
	pool := db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: 4})
	defer pool.Close()
	centralHost := ""
	if cfg.PublicURL != "" {
		_, centralHost = platformdb.DeriveSlugHost(cfg.PublicURL)
	}
	im := &tenantexport.Importer{
		Plat: plat, Pool: pool, Keyring: kr, Domain: cfg.TenantDomain, DataDir: cfg.DataDir,
		Hosts: platform.NewHostIndex(plat, centralHost),
		Slugs: &platform.Slugs{DB: plat, CentralHost: centralHost},
		Audit: &platform.Audit{DB: plat},
	}
	rep, err := im.ImportInstallation(ctx, tenantexport.InstallationOptions{SourceDir: *srcDir, SourceMasterKey: srcKey, Slug: *slug, NoCopyWorkspaces: *noCopy, DryRun: *dry})
	if err != nil {
		return err
	}
	if *resync && !*dry {
		res, rerr := resyncWebhooks(ctx, cfg, plat, pool, kr, rep.TenantID, rep.Host)
		if rerr != nil {
			rep.Warnings = append(rep.Warnings, "não foi possível recriar os webhooks: "+rerr.Error())
			rep.WebhooksPending = append(rep.WebhooksPending, "todos")
		} else {
			rep.WebhooksPending = res.Pending
		}
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// runExport grava o pacote de um tenant (sem segredos nem sessões). Numa instalação standalone, --slug é opcional: vale o
// único tenant. O pacote é criado com permissão só do dono e nunca sobrescreve um arquivo existente.
func runExport(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	file := fs.String("out", "", "")
	slug := fs.String("slug", "", "")
	if err := fs.Parse(args); err != nil || *file == "" {
		return errors.New(tenantUsage)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	plat, err := platformdb.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer plat.Close()
	id, tenantSlug, err := pickTenant(ctx, plat, *slug)
	if err != nil {
		return err
	}
	pool := db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: 4})
	defer pool.Close()
	f, err := os.OpenFile(*file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("criar o arquivo do pacote: %w", err)
	}
	m, err := tenantexport.Export(ctx, pool, id, tenantSlug, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(*file)
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(m)
}

// runImportPackage importa um pacote numa instalação standalone nova e vazia.
func runImportPackage(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New(tenantUsage)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	plat, err := platformdb.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer plat.Close()
	pool := db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: 4})
	defer pool.Close()
	rep, err := (&tenantexport.PackageImporter{Plat: plat, Pool: pool, DataDir: cfg.DataDir, PublicURL: cfg.PublicURL}).Import(ctx, f)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// pickTenant escolhe o tenant a exportar: o do slug, ou o único ativo.
func pickTenant(ctx context.Context, plat *db.DB, slug string) (id, tenantSlug string, err error) {
	q, args := `SELECT id, slug FROM tenants WHERE state = 'active'`, []any{}
	if slug != "" {
		q, args = q+` AND slug = ?`, append(args, strings.ToLower(strings.TrimSpace(slug)))
	}
	rows, err := plat.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		if err := rows.Scan(&id, &tenantSlug); err != nil {
			return "", "", err
		}
		n++
	}
	switch {
	case n == 0:
		return "", "", errors.New("não há tenant ativo para exportar")
	case n > 1:
		return "", "", errors.New("há mais de um tenant ativo; informe --slug")
	}
	return id, tenantSlug, nil
}
