package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

// errNoCentralURL é devolvido quando o modo multi-tenant sobe sem domínio para os tenants.
var errNoCentralURL = errors.New("o modo multi-tenant precisa de PUBLIC_URL (endereço da central) e TENANT_DOMAIN (domínio dos tenants)")

// Runtime reúne o que o processo precisa da plataforma depois do arranque: os bancos, o modo, as chaves e os hosts.
type Runtime struct {
	Cfg     *config.Config
	Plat    *db.DB // platform.db
	Pool    *db.Pool
	DB      *db.DB // banco roteado dos tenants (no standalone, com o tenant único como padrão)
	Mode    Mode
	Keyring *secrets.Keyring
	Sealer  secrets.Sealer
	Hosts   *HostIndex
	// TenantID é o tenant único do modo standalone.
	TenantID string
	// Legacy descreve a migração da instalação anterior, quando houve.
	Legacy *platformdb.LegacyResult

	mu             sync.Mutex
	legacyKeys     map[string]bool
	legacySessions map[string]bool
}

// Boot abre a plataforma: migra a instalação anterior (se houver), resolve o modo, abre e migra os bancos dos tenants e
// prepara as chaves. No standalone garante o tenant único (cria o primeiro numa instalação nova).
func Boot(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Runtime, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("criar diretório de dados: %w", err)
	}
	legacy, err := platformdb.MigrateLegacy(ctx, platformdb.LegacyOptions{DataDir: cfg.DataDir, PublicURL: cfg.PublicURL})
	if err != nil {
		return nil, fmt.Errorf("migrar o banco da instalação anterior: %w", err)
	}
	if legacy.Migrated {
		log.Info("instalação anterior migrada para o primeiro tenant", "tenant", legacy.TenantID, "backup", legacy.Backup)
	}
	plat, err := platformdb.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("abrir platform.db: %w", err)
	}
	rt := &Runtime{Cfg: cfg, Plat: plat, Legacy: legacy, legacyKeys: map[string]bool{}, legacySessions: map[string]bool{}}
	fail := func(err error) (*Runtime, error) { _ = rt.Close(); return nil, err }

	if rt.Mode, err = ResolveMode(ctx, plat, cfg.Mode); err != nil {
		return fail(err)
	}
	if rt.Keyring, err = secrets.NewKeyring(cfg.SecretKey); err != nil {
		return fail(err)
	}
	rt.Keyring.SetLegacy(func(id string) bool { rt.mu.Lock(); defer rt.mu.Unlock(); return rt.legacyKeys[id] })
	rt.Pool = db.NewPool(cfg.DataDir, db.PoolOptions{MaxOpen: cfg.TenantDBOpen})

	ids, err := rt.loadTenants(ctx)
	if err != nil {
		return fail(err)
	}
	if rt.Mode == MultiTenant {
		if err := rt.bootMulti(ctx, ids, log); err != nil {
			return fail(err)
		}
		return rt, nil
	}
	switch len(ids) {
	case 0:
		if rt.TenantID, err = rt.createFirstTenant(ctx); err != nil {
			return fail(err)
		}
		ids = []string{rt.TenantID}
	case 1:
		rt.TenantID = ids[0]
	default:
		return fail(fmt.Errorf("a instalação standalone tem %d tenants; ela só pode ter um (converta para multi-tenant)", len(ids)))
	}
	if failed := rt.Pool.MigrateAll(ctx, ids, 4); len(failed) > 0 {
		for id, e := range failed {
			return fail(fmt.Errorf("migrar o banco do tenant %s: %w", id, e))
		}
	}

	rt.DB = rt.Pool.DBFor(rt.TenantID)
	rt.Sealer = rt.Keyring.SealerFor(rt.TenantID)
	rt.Hosts = NewHostIndex(plat, "")
	if err := rt.Hosts.Reload(ctx); err != nil {
		return fail(err)
	}
	return rt, nil
}

// bootMulti prepara o modo multi-tenant: migra o banco de cada tenant (um que falha vira migration_failed e sai do ar, sem
// derrubar os outros), monta o banco roteado sem tenant padrão e o índice de hosts com o host da central.
func (r *Runtime) bootMulti(ctx context.Context, ids []string, log *slog.Logger) error {
	if r.Cfg.PublicURL == "" || r.Cfg.TenantDomain == "" {
		return errNoCentralURL
	}
	for id, e := range r.Pool.MigrateAll(ctx, ids, 4) {
		log.Error("a migração do banco do tenant falhou; ele fica fora do ar até ser corrigido", "tenant", id, "err", e)
		if _, err := r.Plat.Write.ExecContext(ctx, `UPDATE tenants SET state = ? WHERE id = ? AND state IN ('active', 'suspended')`, StateMigrationFailed, id); err != nil {
			return err
		}
	}
	r.DB = r.Pool.DB()
	r.Sealer = r.Keyring.Sealer()
	_, centralHost := platformdb.DeriveSlugHost(r.Cfg.PublicURL)
	r.Hosts = NewHostIndex(r.Plat, centralHost)
	return r.Hosts.Reload(ctx)
}

// TenantIDs devolve os tenants ativos, que são os que recebem as tarefas periódicas.
func (r *Runtime) TenantIDs(ctx context.Context) []string {
	rows, err := r.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE state = 'active' ORDER BY created_at`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// loadTenants lê os tenants vivos e as marcas de legado, e devolve os ids.
func (r *Runtime) loadTenants(ctx context.Context) ([]string, error) {
	rows, err := r.Plat.Read.QueryContext(ctx, `SELECT id, legacy_keys, legacy_sessions FROM tenants WHERE state != 'removed' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	r.mu.Lock()
	defer r.mu.Unlock()
	for rows.Next() {
		var id string
		var keys, sess int
		if err := rows.Scan(&id, &keys, &sess); err != nil {
			return nil, err
		}
		r.legacyKeys[id], r.legacySessions[id] = keys == 1, sess == 1
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// createFirstTenant registra o tenant único de uma instalação nova: tenant, endereço principal e a organização no banco dele.
func (r *Runtime) createFirstTenant(ctx context.Context) (string, error) {
	id := db.NewID()
	slug, host := platformdb.DeriveSlugHost(r.Cfg.PublicURL)
	now := db.Now()
	tx, err := r.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at, created_by) VALUES (?, ?, 'Averitor', 'active', ?, 'instalação')`, id, slug, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, host, id, now); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if err := r.Pool.Migrate(ctx, id); err != nil {
		return "", err
	}
	if err := orgctx.EnsureWithID(orgctx.With(ctx, id), r.Pool.DB(), id, "Averitor"); err != nil {
		return "", err
	}
	return id, nil
}

// SessionKey devolve a chave de assinatura das sessões do tenant do contexto (ou do tenant único). O tenant legado mantém a
// chave antiga, para as sessões já abertas continuarem valendo depois da atualização.
func (r *Runtime) SessionKey(ctx context.Context) []byte {
	id, ok := db.TenantFrom(ctx)
	if !ok {
		id = r.TenantID
	}
	r.mu.Lock()
	legacy := r.legacySessions[id]
	r.mu.Unlock()
	if legacy {
		return auth.LegacySessionKey(r.Cfg.SecretKey)
	}
	return auth.TenantSessionKey(r.Keyring.TenantKey(id))
}

// ClearLegacyKeys registra que todos os segredos do tenant já foram regravados com a chave dele.
func (r *Runtime) ClearLegacyKeys(ctx context.Context, tenantID string) error {
	if _, err := r.Plat.Write.ExecContext(ctx, `UPDATE tenants SET legacy_keys = 0 WHERE id = ?`, tenantID); err != nil {
		return err
	}
	r.mu.Lock()
	r.legacyKeys[tenantID] = false
	r.mu.Unlock()
	return nil
}

// LegacyKeys diz se o tenant ainda tem segredos cifrados com a chave mestra pura.
func (r *Runtime) LegacyKeys(tenantID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.legacyKeys[tenantID]
}

// Close fecha os bancos.
func (r *Runtime) Close() error {
	var first error
	if r.Pool != nil {
		first = r.Pool.Close()
	}
	if r.Plat != nil {
		if err := r.Plat.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
