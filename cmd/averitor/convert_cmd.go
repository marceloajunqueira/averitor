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
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

const convertUsage = `uso: averitor convert-to-multi-tenant --central-url <https://central.empresa.com> --slug <slug> --by <seu-email> --login-provider <arquivo.json> [--dry-run]

Converte esta instalação standalone em multi-tenant: o tenant existente passa a viver em <slug>.<TENANT_DOMAIN> (o endereço atual
vira um alias que redireciona), e quem converte mais a lista SUPER_ADMIN_EMAILS viram super admins da central. Os dados do tenant
não mudam. A conversão inversa não existe. Use --dry-run para validar e ver o que mudaria, sem gravar nada.

O arquivo do login da central tem {"issuer": "...", "clientId": "...", "clientSecret": "..."} e é lido só de arquivo.
Depois de converter, pare o servidor, ponha PUBLIC_URL e TENANT_DOMAIN apontando para a central e os tenants e suba de novo.`

// runConvert executa "averitor convert-to-multi-tenant".
func runConvert(ctx context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("convert-to-multi-tenant", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	central := fs.String("central-url", "", "")
	slug := fs.String("slug", "", "")
	by := fs.String("by", "", "")
	loginFile := fs.String("login-provider", "", "")
	dry := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args); err != nil || *central == "" || *slug == "" || *by == "" || *loginFile == "" {
		return errors.New(convertUsage)
	}
	raw, err := os.ReadFile(*loginFile)
	if err != nil {
		return fmt.Errorf("ler o arquivo do login da central: %w", err)
	}
	var login platform.CentralLoginConfig
	if err := json.Unmarshal(raw, &login); err != nil {
		return fmt.Errorf("arquivo do login da central: %w", err)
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
	kr, err := secrets.NewKeyring(cfg.SecretKey)
	if err != nil {
		return err
	}
	pool := db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: 4})
	defer pool.Close()
	conv := &platform.Converter{
		Plat: plat, Pool: pool, Keyring: kr, Ready: platform.MultiTenantSupported,
		Slugs: &platform.Slugs{DB: plat}, Audit: &platform.Audit{DB: plat},
		TestLogin: func(ctx context.Context, c platform.CentralLoginConfig) error {
			tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			_, err := auth.NewOIDC(tctx, config.OIDC{Issuer: c.Issuer, ClientID: c.ClientID, ClientSecret: c.ClientSecret}, strings.TrimRight(*central, "/")+"/central/auth/callback")
			return err
		},
	}
	rep, err := conv.Convert(ctx, platform.ConvertOptions{CentralURL: *central, TenantDomain: cfg.TenantDomain, Slug: *slug, Executor: *by,
		FixedAdmins: cfg.SuperAdminEmails, Login: login, DryRun: *dry})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
