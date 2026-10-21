package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/secrets"
)

// MultiTenantSupported diz se esta versão sobe uma instalação em modo multi-tenant. Se for falso, a conversão só aceita
// DryRun: converter de verdade deixaria a instalação num modo que não inicia.
const MultiTenantSupported = true

// Erros da conversão; todos acontecem antes de qualquer gravação.
var (
	ErrAlreadyMulti    = errors.New("esta instalação já é multi-tenant")
	ErrConvertNotReady = errors.New("esta versão não sobe o modo multi-tenant; só --dry-run está disponível")
	ErrLoginNotTested  = errors.New("o login da central não passou no teste; nada foi alterado")
	ErrCentralClash    = errors.New("o endereço da central não pode ser o do tenant")
	ErrNotOneTenant    = errors.New("a conversão exige uma instalação standalone com exatamente um tenant ativo")
)

// ConvertOptions configura Convert.
type ConvertOptions struct {
	CentralURL   string // endereço da central, por exemplo https://central.acme.com
	TenantDomain string // sufixo dos tenants (TENANT_DOMAIN)
	Slug         string // slug do tenant existente
	Executor     string // e-mail de quem converte: vira super admin
	FixedAdmins  []string
	Login        CentralLoginConfig
	DryRun       bool
}

// ConvertReport diz o que a conversão fez (ou faria).
type ConvertReport struct {
	DryRun      bool     `json:"dryRun"`
	TenantID    string   `json:"tenantId"`
	CentralHost string   `json:"centralHost"`
	OldHost     string   `json:"oldHost"`
	NewHost     string   `json:"newHost"`
	AliasDays   int      `json:"aliasDays"`
	SuperAdmins []string `json:"superAdmins"`
	Backup      string   `json:"backup,omitempty"`
	Warnings    []string `json:"warnings"`
}

// Converter converte uma instalação standalone em multi-tenant.
type Converter struct {
	Plat    *db.DB
	Pool    *db.Pool
	Keyring *secrets.Keyring
	Slugs   *Slugs
	Audit   *Audit
	// Ready libera a conversão de verdade (MultiTenantSupported); sem ele só o DryRun roda.
	Ready bool
	// TestLogin valida o provedor de login da central (descoberta do emissor); obrigatório fora do DryRun.
	TestLogin func(ctx context.Context, cfg CentralLoginConfig) error
	Now       func() time.Time
}

func (c *Converter) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Convert faz a conversão numa única transação em platform.db: se qualquer passo falhar, a instalação continua standalone e
// sem perda. Antes disso valida tudo (modo, slug, endereços, login testado) e guarda uma cópia do banco do tenant. Os dados do
// tenant não mudam; só passam a ser alcançados pelo subdomínio, e o endereço antigo vira um alias que redireciona por 30 dias.
func (c *Converter) Convert(ctx context.Context, opt ConvertOptions) (*ConvertReport, error) {
	mode, err := ResolveMode(ctx, c.Plat, "")
	if err != nil {
		return nil, err
	}
	if mode == MultiTenant {
		return nil, ErrAlreadyMulti
	}
	if !opt.DryRun && !c.Ready {
		return nil, ErrConvertNotReady
	}
	rows, err := c.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE state = 'active'`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 1 {
		return nil, ErrNotOneTenant
	}
	tenantID := ids[0]

	exec, err := NormalizeEmail(opt.Executor)
	if err != nil {
		return nil, fmt.Errorf("quem converte: %w", err)
	}
	fixed := []string{}
	for _, raw := range opt.FixedAdmins {
		e, err := NormalizeEmail(raw)
		if err != nil {
			return nil, fmt.Errorf("SUPER_ADMIN_EMAILS: %w", err)
		}
		fixed = append(fixed, e)
	}
	cu, err := url.Parse(strings.TrimSpace(opt.CentralURL))
	if err != nil || (cu.Scheme != "https" && cu.Scheme != "http") || cu.Hostname() == "" {
		return nil, fmt.Errorf("endereço da central inválido: %q", opt.CentralURL)
	}
	centralHost := NormalizeHost(cu.Host)
	domain := strings.ToLower(strings.TrimPrefix(opt.TenantDomain, "."))
	if domain == "" {
		return nil, ErrNoTenantDomain
	}
	slug, err := c.Slugs.Check(ctx, opt.Slug, tenantID)
	if err != nil {
		return nil, err
	}
	newHost := slug + "." + domain
	var oldHost string
	_ = c.Plat.Read.QueryRowContext(ctx, `SELECT host FROM tenant_hosts WHERE tenant_id = ? AND kind = 'primary'`, tenantID).Scan(&oldHost)
	if centralHost == newHost {
		return nil, ErrCentralClash
	}
	// a central pode ficar no endereço que a instalação tem hoje: ele deixa de ser do tenant (que passa para o subdomínio) e não
	// vira alias, porque a central responde nele
	reuseOldHost := centralHost == NormalizeHost(oldHost)
	login := opt
	login.Login.Issuer = strings.TrimRight(strings.TrimSpace(login.Login.Issuer), "/")
	if login.Login.Issuer == "" || login.Login.ClientID == "" || login.Login.ClientSecret == "" {
		return nil, errors.New("informe o emissor, o identificador e o segredo do login da central")
	}

	admins := append([]string{}, fixed...)
	if !contains(admins, exec) {
		admins = append(admins, exec)
	}
	days := IntSetting(ctx, c.Plat, SettingAliasDays)
	rep := &ConvertReport{DryRun: opt.DryRun, TenantID: tenantID, CentralHost: centralHost, OldHost: oldHost, NewHost: newHost, AliasDays: days, SuperAdmins: admins,
		Warnings: []string{
			"cadastre no provedor de login do tenant o endereço de retorno https://" + newHost + "/auth/callback",
			"cadastre no provedor de login da central o endereço de retorno " + cu.Scheme + "://" + centralHost + "/central/auth/callback",
			"aponte o DNS curinga *." + domain + " e a central " + centralHost + " para esta instalação, com certificado para ambos",
			"troque PUBLIC_URL para " + strings.TrimRight(opt.CentralURL, "/") + " e defina SUPER_ADMIN_EMAILS antes de reiniciar",
			"recrie os webhooks de Git dos apps com o endereço novo (averitor tenant resync-webhooks --slug " + slug + "); o endereço antigo redireciona por " + fmt.Sprint(days) + " dias",
			"as sessões abertas serão encerradas: todos entram de novo",
		}}
	if reuseOldHost {
		rep.Warnings = append(rep.Warnings, "o endereço atual ("+oldHost+") passa a ser da central: ele não redireciona para o tenant; avise as pessoas do endereço novo "+newHost)
	}
	if opt.DryRun {
		return rep, nil
	}

	// o login da central só vale se o provedor respondeu agora
	if c.TestLogin == nil || c.TestLogin(ctx, login.Login) != nil {
		return nil, ErrLoginNotTested
	}
	secret, err := c.Keyring.Platform().Seal(ctx, []byte(login.Login.ClientSecret))
	if err != nil {
		return nil, err
	}
	backup, err := c.backupTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("guardar a cópia de segurança do banco do tenant: %w", err)
	}
	rep.Backup = backup

	now := c.now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	until := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339Nano)
	cfgJSON, _ := json.Marshal(map[string]string{"issuer": login.Login.Issuer, "clientId": login.Login.ClientID})
	tx, err := c.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	steps := []stmt{
		{`UPDATE tenants SET slug = ? WHERE id = ?`, []any{slug, tenantID}},
	}
	if oldHost != newHost {
		retire := stmt{`UPDATE tenant_hosts SET kind = 'alias', expires_at = ? WHERE tenant_id = ? AND kind = 'primary'`, []any{until, tenantID}}
		if reuseOldHost {
			retire = stmt{`DELETE FROM tenant_hosts WHERE tenant_id = ? AND kind = 'primary'`, []any{tenantID}}
		}
		steps = append(steps,
			retire,
			stmt{`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, []any{newHost, tenantID, stamp}},
			stmt{`INSERT INTO slug_reservations (slug, tenant_id, reserved_until) VALUES (?, ?, ?) ON CONFLICT(slug) DO NOTHING`, []any{slug, tenantID, until}},
		)
	}
	for _, e := range admins {
		src := SourceRegistered
		if contains(fixed, e) {
			src = SourceEnv
		}
		steps = append(steps, stmt{`INSERT INTO super_admins (email, display_name, source, created_by, created_at) VALUES (?, '', ?, 'conversão', ?)
		   ON CONFLICT(email) DO UPDATE SET source = excluded.source`, []any{e, src, stamp}})
	}
	steps = append(steps,
		stmt{`INSERT INTO central_login (id, kind, config, secret_enc, enabled) VALUES (1, 'oidc', ?, ?, 1)
		   ON CONFLICT(id) DO UPDATE SET config = excluded.config, secret_enc = excluded.secret_enc, enabled = 1`, []any{string(cfgJSON), secret}},
		// o modo é o último passo: só vale se todos os outros gravaram
		stmt{`INSERT OR REPLACE INTO install_meta (key, value) VALUES ('mode', 'multi-tenant')`, nil},
	)
	for _, s := range steps {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, ErrSlugTaken
			}
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// sessões e janelas de edição abertas valiam para o endereço antigo
	_ = c.Pool.With(ctx, tenantID, func(tc context.Context) error {
		d := c.Pool.DB()
		_, _ = d.Write.ExecContext(orgctx.With(tc, tenantID), `DELETE FROM sessions`)
		_, _ = d.Write.ExecContext(orgctx.With(tc, tenantID), `DELETE FROM window_sessions`)
		return nil
	})
	if c.Audit != nil {
		_ = c.Audit.Record(ctx, AuditEvent{Actor: exec, Action: "install.convert_to_multi_tenant", TenantID: tenantID, TargetType: "install",
			Details: map[string]any{"slug": slug, "centralHost": centralHost, "superAdmins": len(admins)}})
	}
	return rep, nil
}

type stmt struct {
	q    string
	args []any
}

// backupTenant guarda uma cópia consistente do banco do tenant ao lado dele, antes de qualquer mudança.
func (c *Converter) backupTenant(ctx context.Context, tenantID string) (string, error) {
	path := filepath.Join(filepath.Dir(c.Pool.Path(tenantID)), "tenant.db.pre-convert-"+c.now().UTC().Format("20060102T150405"))
	err := c.Pool.With(ctx, tenantID, func(tc context.Context) error {
		_, err := c.Pool.DB().Write.ExecContext(tc, `VACUUM INTO ?`, path)
		return err
	})
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
