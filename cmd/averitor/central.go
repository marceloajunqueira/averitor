package main

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api"
	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/wshosts"
)

// centralParts são as peças do host da central que o resto do arranque precisa: o roteador e os tenants (ciclo de vida).
type centralParts struct {
	Handler http.Handler
	Tenants *platform.Tenants
}

// centralOptions reúne o que a central pega do grafo de serviços do tenant.
type centralOptions struct {
	Hooks platform.Hooks
	// Ops é a operação global (servidor e ambientes de todos os tenants); nil não monta as rotas.
	Ops *api.PlatformOpsAPI
	// Hosts são os hosts de ambientes (spec 005); nil não monta as rotas.
	Hosts *api.HostsAPI
	// Support abre as sessões de suporte (entrada de um super admin no portal de um tenant).
	Support *platform.Support
	// Gateway é o acesso aos apps (rotas internas do gateway); nil quando o gateway não está configurado.
	Gateway *api.AppAccessAPI
	// Moves, Servers e Guard são o servidor por tenant (spec 006): movimentação do tenant, escolha do servidor e recusa de suspender e
	// remover durante a manutenção; nil quando o multi-tenant não tem esse recurso.
	Moves *wshosts.TenantMoveService
	// Limits e Alerts são a cota do tenant (spec 006) e os alertas da central (aviso de sobrealocação ao salvar).
	Limits  *tenantlimits.Store
	Alerts  *platform.Alerts
	Servers platform.HostChooser
	Guard   func(ctx context.Context, tenantID string) error
	// InstanceBackup é o backup do próprio Averitor (configuração, integrações e lista da central); nil não monta as rotas.
	InstanceBackup *api.InstanceBackupAPI
	// VolumeLimits são as rotas do limite de volumes dos apps publicados (spec 007); nil não monta.
	VolumeLimits *api.CentralVolumeLimits
	// AfterRename roda depois de renomear o slug de um tenant (pasta do tenant no destino de backup).
	AfterRename func(ctx context.Context, tenantID string)
}

// buildCentral monta o roteador do host da central (super admins, login próprio, tenants, auditoria) sobre o platform.db.
func buildCentral(ctx context.Context, rt *platform.Runtime, cfg *config.Config, log *slog.Logger, webFS fs.FS, opt centralOptions) (*centralParts, error) {
	_, centralHost := platformdb.DeriveSlugHost(cfg.PublicURL)
	audit := &platform.Audit{DB: rt.Plat}
	admins := &platform.SuperAdmins{DB: rt.Plat, Audit: audit}
	if err := admins.SyncFixed(ctx, cfg.SuperAdminEmails); err != nil {
		return nil, err
	}
	login := &platform.CentralLogin{
		DB: rt.Plat, Keyring: rt.Keyring, Admins: admins, RedirectURL: cfg.PublicURL + "/central/auth/callback",
		Factory: func(ctx context.Context, c config.OIDC, redirect string) (auth.IdentityProvider, error) {
			return auth.NewOIDC(ctx, c, redirect)
		},
	}
	tenants := &platform.Tenants{
		Plat: rt.Plat, Pool: rt.Pool, Domain: cfg.TenantDomain, Audit: audit, Hosts: rt.Hosts, Log: log, Hooks: opt.Hooks, Servers: opt.Servers, Guard: opt.Guard, AfterRename: opt.AfterRename,
		Slugs:   &platform.Slugs{DB: rt.Plat, CentralHost: centralHost},
		Invites: &platform.Invites{DB: rt.Plat},
		Users:   users.New(rt.DB),
	}
	scheme := "https"
	if strings.HasPrefix(strings.ToLower(cfg.PublicURL), "http://") {
		scheme = "http"
	}
	ct := &api.CentralTenants{Tenants: tenants, Audit: audit, Support: opt.Support, Log: log, Scheme: scheme, Moves: opt.Moves, Limits: opt.Limits}
	mounts := []func(*http.ServeMux, func(http.Handler) http.Handler){ct.Mount}
	if opt.Ops != nil {
		mounts = append(mounts, opt.Ops.Mount)
	}
	if opt.Hosts != nil {
		mounts = append(mounts, opt.Hosts.Mount)
	}
	if opt.Limits != nil {
		cl := &api.CentralLimits{Limits: opt.Limits, Tenants: tenants}
		if opt.Alerts != nil {
			cl.Overcommit = func(r *http.Request, o tenantlimits.Overcommit) {
				_, _ = opt.Alerts.Create(r.Context(), platform.Alert{Kind: "limits_overcommit", Severity: "medium", MessageKey: "alert.limits_overcommit", Params: map[string]any{"host": o.HostName}})
			}
		}
		mounts = append(mounts, cl.Mount)
	}
	if opt.Limits != nil && opt.Hosts != nil && opt.Hosts.Svc != nil {
		mounts = append(mounts, (&api.CentralOpsAPI{Hosts: opt.Hosts.Svc, Limits: opt.Limits, Tenants: tenants}).Mount)
	}
	if opt.Moves != nil {
		mounts = append(mounts, (&api.CentralMoves{Moves: opt.Moves, Tenants: tenants}).Mount)
	}
	if opt.VolumeLimits != nil {
		opt.VolumeLimits.Tenants = tenants
		mounts = append(mounts, opt.VolumeLimits.Mount)
	}
	if opt.InstanceBackup != nil {
		opt.InstanceBackup.CentralAudit = audit
		mounts = append(mounts, opt.InstanceBackup.MountCentral)
	}
	deps := api.CentralDeps{
		Log: log, PublicURL: cfg.PublicURL, Login: login, Admins: admins, Audit: audit,
		SetupToken: cfg.BootstrapToken, SetupEmail: cfg.BootstrapAdminEmail, Web: webFS, Mounts: mounts,
	}
	if opt.Gateway != nil {
		deps.Public = append(deps.Public, opt.Gateway.MountInternal)
	}
	return &centralParts{Handler: api.CentralRouter(deps), Tenants: tenants}, nil
}

// gatewayFetch monta o snapshot do gateway com os apps de todos os tenants (e, com PORTAL_UPSTREAM, os hosts da central e dos
// tenants). Tenant suspenso ou em remoção entra como suspenso: o gateway responde "indisponível" até para app público.
func gatewayFetch(rt *platform.Runtime, svc *appaccess.Service, portalUpstream string) func(ctx context.Context) (*gateway.Snapshot, string, error) {
	return func(ctx context.Context) (*gateway.Snapshot, string, error) {
		rows, err := rt.Plat.Read.QueryContext(ctx, `SELECT id, state FROM tenants WHERE state IN ('active', 'suspended', 'removing') ORDER BY id`)
		if err != nil {
			return nil, "", err
		}
		var tenants []appaccess.TenantRoute
		for rows.Next() {
			var t appaccess.TenantRoute
			var state string
			if err := rows.Scan(&t.ID, &state); err != nil {
				rows.Close()
				return nil, "", err
			}
			t.Suspended, t.Console = state != platform.StateActive, rt.TenantURL(t.ID)
			tenants = append(tenants, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, "", err
		}
		portals, err := portalRoutes(ctx, rt, portalUpstream)
		if err != nil {
			return nil, "", err
		}
		return svc.SnapshotAll(ctx, tenants, portals)
	}
}

// portalRoutes lista os hosts de portal: a central e cada endereço de tenant (inclusive os antigos que ainda redirecionam).
func portalRoutes(ctx context.Context, rt *platform.Runtime, upstream string) (map[string]gateway.PortalRoute, error) {
	if upstream == "" {
		return nil, nil
	}
	out := map[string]gateway.PortalRoute{}
	_, central := platformdb.DeriveSlugHost(rt.Cfg.PublicURL)
	out[central] = gateway.PortalRoute{Kind: gateway.PortalCentral, Upstream: upstream}
	rows, err := rt.Plat.Read.QueryContext(ctx, `
		SELECT th.host, t.id, t.state FROM tenant_hosts th JOIN tenants t ON t.id = th.tenant_id
		WHERE t.state != 'removed' AND (th.expires_at IS NULL OR th.expires_at = '' OR th.expires_at > ?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host, id, state string
		if err := rows.Scan(&host, &id, &state); err != nil {
			return nil, err
		}
		if platform.NormalizeHost(host) == central {
			continue // o endereço da central nunca é de um tenant
		}
		out[platform.NormalizeHost(host)] = gateway.PortalRoute{Kind: gateway.PortalTenant, TenantID: id, State: state, Upstream: upstream}
	}
	return out, rows.Err()
}
