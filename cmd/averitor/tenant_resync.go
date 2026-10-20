package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/providers/publisher/coolify"
	"github.com/averitor/averitor/internal/providers/repo/gitea"
	"github.com/averitor/averitor/internal/providers/repo/github"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

// resyncWebhooks recria os webhooks de Git e os ganchos de publicação dos apps do tenant com o endereço dele. Usa só a etapa
// idempotente de webhooks do provisionamento; nada além disso é alterado, e os webhooks antigos não são apagados.
// O segredo do webhook de varredura é derivado da chave do tenant (o recebimento por tenant, T129, valida com a mesma chave).
func resyncWebhooks(ctx context.Context, cfg *config.Config, plat *db.DB, pool *db.Pool, kr *secrets.Keyring, tenantID, host string) (*provisioning.ResyncResult, error) {
	scheme := "https"
	if strings.HasPrefix(strings.ToLower(cfg.PublicURL), "http://") {
		scheme = "http"
	}
	d := pool.DB()
	sealer := kr.Sealer()
	registry := providers.NewRegistry(nil)
	connSvc := connections.New(d, sealer, registry)
	registry.SetSource(connSvc)
	registry.RegisterRepo("gitea", gitea.New)
	registry.RegisterRepo("github", github.New)
	registry.RegisterPublisher("coolify", coolify.New)
	registry.SetIdentityTester(auth.TestIdentity)
	deps := &provisioning.StepDeps{
		Providers: registry, Conns: connSvc, Apps: apps.NewRepo(d), Areas: areas.NewRepo(d), Users: users.New(d),
		PublicURL: scheme + "://" + host, MasterKey: kr.TenantKey(tenantID),
	}
	tctx := orgctx.With(ctx, tenantID)
	return deps.ResyncWebhooks(tctx, tenantID, recipes.NewRepo(d).GetVersion)
}

// tenantBySlug devolve o id e o endereço principal do tenant de um slug.
func tenantBySlug(ctx context.Context, plat *db.DB, slug string) (id, host string, err error) {
	err = plat.Read.QueryRowContext(ctx,
		`SELECT t.id, COALESCE((SELECT h.host FROM tenant_hosts h WHERE h.tenant_id = t.id AND h.kind = 'primary'), '')
		 FROM tenants t WHERE t.slug = ? AND t.state = 'active'`, strings.ToLower(strings.TrimSpace(slug))).Scan(&id, &host)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("não há tenant ativo com o endereço %q", slug)
	}
	return id, host, err
}
