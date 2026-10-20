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

const tenantUsage = `uso: averitor tenant import-installation --source-data <pasta> --slug <slug> [--source-secret-key-file <arquivo>] [--no-copy-workspaces] [--dry-run]

Importa uma instalação standalone existente como tenant desta instalação (que precisa estar em modo multi-tenant). A pasta de
origem pode estar montada só para leitura e nunca é alterada. A chave mestra da origem é lida só de arquivo; sem ela, os
segredos vão para a lista de recadastro.`

// runTenant executa os comandos "averitor tenant ...", feitos para rodar com o servidor desta instalação parado ou no
// mesmo contêiner (o banco usa travas do SQLite).
func runTenant(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	if len(args) == 0 || args[0] != "import-installation" {
		return errors.New(tenantUsage)
	}
	fs := flag.NewFlagSet("import-installation", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	srcDir := fs.String("source-data", "", "")
	slug := fs.String("slug", "", "")
	keyFile := fs.String("source-secret-key-file", "", "")
	noCopy := fs.Bool("no-copy-workspaces", false, "")
	dry := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args[1:]); err != nil || *srcDir == "" || *slug == "" {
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
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	if cfg.TenantDomain == "" {
		return platform.ErrNoTenantDomain
	}
	plat, err := platformdb.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer plat.Close()
	mode, err := platform.ResolveMode(ctx, plat, cfg.Mode)
	if err != nil {
		return err
	}
	if mode != platform.MultiTenant {
		return errors.New("esta instalação está em modo standalone; só uma instalação multi-tenant recebe tenants importados")
	}
	kr, err := secrets.NewKeyring(cfg.SecretKey)
	if err != nil {
		return err
	}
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
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
