package tenantexport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

// Erros da importação de uma instalação existente; todos acontecem antes de qualquer gravação.
var (
	ErrSourceMissing     = errors.New("a pasta de dados da origem não tem averitor.db nem tenants/*/tenant.db")
	ErrSourceMultiOrg    = errors.New("a origem tem mais de uma organização; só uma instalação standalone pode ser importada")
	ErrSourceRunning     = errors.New("a origem tem ambientes ligados; pare a instalação de origem antes de importar")
	ErrSourceUnclean     = errors.New("a origem não foi encerrada por inteiro (há dados pendentes no -wal); pare-a com calma e tente de novo")
	ErrSourceNewer       = errors.New("o esquema da origem é mais novo que o desta instalação; atualize o Averitor primeiro")
	ErrAppIDCollision    = errors.New("há apps da origem com identificador igual ao de apps de outro tenant")
	ErrAlreadyImported   = errors.New("esta instalação já foi importada como tenant")
	ErrSourceUnreadable  = errors.New("a origem tem arquivos ilegíveis")
	ErrWorkspaceMismatch = errors.New("a cópia de uma pasta de trabalho não confere com a origem")
)

// SecretRef aponta um segredo que não pôde ser aberto na importação e precisa ser recadastrado.
type SecretRef struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	Key    string `json:"key"`
}

// WorkspaceReport é o resultado da cópia da pasta de trabalho de um app.
type WorkspaceReport struct {
	AppID string `json:"appId"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// InstallationOptions configura ImportInstallation.
type InstallationOptions struct {
	SourceDir string // pasta de dados da instalação de origem (pode estar montada só para leitura)
	// SourceMasterKey é a chave mestra da origem; sem ela, os segredos viram uma lista de recadastro.
	SourceMasterKey []byte
	Slug            string
	// NoCopyWorkspaces pula a cópia das pastas de trabalho (quando o volume é compartilhado de outro modo).
	NoCopyWorkspaces bool
	// DryRun valida tudo e relata, sem gravar.
	DryRun bool
	// Step, quando definido, é chamado ao fim de cada passo; um erro devolvido interrompe a importação ali (testes).
	Step func(step string) error
}

// InstallReport é o que a importação fez (ou faria, no DryRun).
type InstallReport struct {
	TenantID        string            `json:"tenantId"`
	Slug            string            `json:"slug"`
	Host            string            `json:"host"`
	DryRun          bool              `json:"dryRun"`
	Counts          map[string]int    `json:"counts"`
	Resealed        int               `json:"resealed"`
	ResecretNeeded  []SecretRef       `json:"resecretNeeded"`
	Workspaces      []WorkspaceReport `json:"workspaces"`
	Warnings        []string          `json:"warnings"`
	LoginNeedsHost  string            `json:"loginNeedsHost"`
	WebhooksPending []string          `json:"webhooksPending"`
}

// Importer importa instalações standalone como tenants de uma instalação multi-tenant.
type Importer struct {
	Plat    *db.DB
	Pool    *db.Pool
	Keyring *secrets.Keyring // da instalação de destino
	Slugs   *platform.Slugs
	Hosts   *platform.HostIndex
	Audit   *platform.Audit
	// Domain é o TENANT_DOMAIN; DataDir, a pasta de dados do destino (onde ficam workspaces/).
	Domain  string
	DataDir string
	Now     func() time.Time
}

type source struct {
	dbPath   string
	tenantID string
	dir      string
	legacyK  bool
}

// findSource acha o banco da origem, na forma anterior à spec 004 (averitor.db) ou na atual (platform.db + um tenant).
func findSource(dir string) (*source, error) {
	s := &source{dir: dir}
	if _, err := os.Stat(filepath.Join(dir, platformdb.LegacyFile)); err == nil {
		s.dbPath, s.legacyK = filepath.Join(dir, platformdb.LegacyFile), true
		return s, nil
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "tenants", "*", "tenant.db"))
	switch len(matches) {
	case 0:
		return nil, ErrSourceMissing
	case 1:
		s.dbPath, s.tenantID = matches[0], filepath.Base(filepath.Dir(matches[0]))
		return s, nil
	}
	return nil, ErrSourceMultiOrg
}

func (im *Importer) now() time.Time {
	if im.Now != nil {
		return im.Now()
	}
	return time.Now()
}

// ImportInstallation traz uma instalação standalone existente para esta instalação como um tenant novo, sem alterar a origem:
// valida as pré-condições, copia o banco com VACUUM INTO, regrava os segredos com a chave do novo tenant, copia as pastas de
// trabalho e só então ativa o tenant. É retomável: uma queda deixa o tenant em provisioning e repetir refaz os passos.
func (im *Importer) ImportInstallation(ctx context.Context, opt InstallationOptions) (*InstallReport, error) {
	step := func(name string) error {
		if opt.Step != nil {
			return opt.Step(name)
		}
		return nil
	}
	src, err := findSource(opt.SourceDir)
	if err != nil {
		return nil, err
	}
	if im.Domain == "" {
		return nil, platform.ErrNoTenantDomain
	}
	if fi, err := os.Stat(src.dbPath + "-wal"); err == nil && fi.Size() > 0 {
		return nil, ErrSourceUnclean
	}
	sdb, err := platformdb.OpenSource(src.dbPath)
	if err != nil {
		return nil, err
	}
	defer sdb.Close()

	orgID, orgName, err := readOrg(ctx, sdb)
	if err != nil {
		return nil, err
	}
	if src.tenantID != "" && src.tenantID != orgID {
		return nil, fmt.Errorf("o tenant da origem (%s) não bate com a organização do banco (%s)", src.tenantID, orgID)
	}
	if err := checkSchema(ctx, sdb); err != nil {
		return nil, err
	}
	var running int
	if err := sdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspaces WHERE state IN ('running', 'starting')`).Scan(&running); err != nil {
		return nil, err
	}
	if running > 0 {
		return nil, ErrSourceRunning
	}
	appIDs, err := columnValues(ctx, sdb, `SELECT id FROM apps`)
	if err != nil {
		return nil, err
	}

	slug, err := im.Slugs.Check(ctx, opt.Slug, orgID)
	if err != nil {
		return nil, err
	}
	var state string
	err = im.Plat.Read.QueryRowContext(ctx, `SELECT state FROM tenants WHERE id = ?`, orgID).Scan(&state)
	switch {
	case err == nil && state != platform.StateProvisioning:
		return nil, ErrAlreadyImported
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	if err := im.checkCollisions(ctx, orgID, appIDs); err != nil {
		return nil, err
	}
	wsReport, err := walkWorkspaces(opt.SourceDir, appIDs)
	if err != nil && !opt.NoCopyWorkspaces {
		return nil, err
	}

	host := slug + "." + strings.TrimPrefix(im.Domain, ".")
	rep := &InstallReport{TenantID: orgID, Slug: slug, Host: host, DryRun: opt.DryRun, Counts: map[string]int{}, Workspaces: wsReport,
		ResecretNeeded: []SecretRef{}, Warnings: []string{}, WebhooksPending: []string{}, LoginNeedsHost: host}
	if opt.NoCopyWorkspaces {
		rep.Workspaces = nil
	}
	if counts, err := tableCounts(ctx, sdb); err == nil {
		rep.Counts = counts
	}
	srcKeys, err := newSourceKeys(opt.SourceMasterKey, orgID)
	if err != nil {
		return nil, err
	}
	if opt.DryRun {
		if err := scanSecrets(ctx, sdb, srcKeys, rep); err != nil {
			return nil, err
		}
		return rep, nil
	}

	if err := im.register(ctx, orgID, orgName, slug, host); err != nil {
		return nil, err
	}
	if err := step("register"); err != nil {
		return nil, err
	}
	if err := im.copyDB(ctx, sdb, orgID, step); err != nil {
		return nil, err
	}
	if err := im.Pool.Migrate(ctx, orgID); err != nil {
		return nil, fmt.Errorf("migrar o banco importado: %w", err)
	}
	if err := step("migrate"); err != nil {
		return nil, err
	}
	rep.Resealed = 0
	if err := im.reseal(ctx, orgID, srcKeys, rep); err != nil {
		return nil, err
	}
	if err := step("reseal"); err != nil {
		return nil, err
	}
	if !opt.NoCopyWorkspaces {
		if err := im.copyWorkspaces(opt.SourceDir, appIDs, rep.Workspaces); err != nil {
			return nil, err
		}
		if err := im.fixDataPaths(ctx, orgID); err != nil {
			return nil, err
		}
	}
	if err := step("workspaces"); err != nil {
		return nil, err
	}
	if err := im.finish(ctx, orgID); err != nil {
		return nil, err
	}
	rep.Warnings = append(rep.Warnings,
		"cadastre o endereço de retorno do login do tenant ("+host+") no provedor de login",
		"os webhooks de Git dos apps ainda apontam para o endereço da instalação de origem; recrie-os para "+host)
	if im.Audit != nil {
		_ = im.Audit.Record(ctx, platform.AuditEvent{Actor: "cli", Action: "tenant.import_installation", TenantID: orgID, TargetType: "tenant", TargetID: orgID,
			Details: map[string]any{"slug": slug, "resealed": rep.Resealed, "resecretNeeded": len(rep.ResecretNeeded), "apps": len(appIDs)}})
	}
	if im.Hosts != nil {
		_ = im.Hosts.Reload(ctx)
	}
	return rep, nil
}

func readOrg(ctx context.Context, d *platformdb.Source) (id, name string, err error) {
	rows, err := d.QueryContext(ctx, `SELECT id, name FROM orgs ORDER BY created_at`)
	if err != nil {
		return "", "", fmt.Errorf("ler a organização da origem: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		if err := rows.Scan(&id, &name); err != nil {
			return "", "", err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	switch {
	case n == 0:
		return "", "", ErrSourceMissing
	case n > 1:
		return "", "", ErrSourceMultiOrg
	}
	return id, name, nil
}

func checkSchema(ctx context.Context, d *platformdb.Source) error {
	known := map[string]bool{}
	for _, n := range db.KnownMigrations() {
		known[n] = true
	}
	rows, err := d.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("ler o esquema da origem: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		if !known[v] {
			return fmt.Errorf("%w: migração %s", ErrSourceNewer, v)
		}
	}
	return rows.Err()
}

func columnValues(ctx context.Context, d *platformdb.Source, q string) ([]string, error) {
	rows, err := d.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	sort.Strings(out)
	return out, rows.Err()
}

func tableCounts(ctx context.Context, d *platformdb.Source) (map[string]int, error) {
	names, err := columnValues(ctx, d, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, n := range names {
		var c int
		if err := d.QueryRowContext(ctx, `SELECT COUNT(1) FROM "`+strings.ReplaceAll(n, `"`, `""`)+`"`).Scan(&c); err != nil {
			return nil, err
		}
		out[n] = c
	}
	return out, nil
}

// checkCollisions recusa a importação se algum app da origem tem o mesmo id de um app de outro tenant: as pastas de trabalho
// são compartilhadas em workspaces/<appId>.
func (im *Importer) checkCollisions(ctx context.Context, self string, appIDs []string) error {
	if len(appIDs) == 0 {
		return nil
	}
	ids, err := columnValues2(ctx, im.Plat, `SELECT id FROM tenants WHERE state != 'removed' AND id != ?`, self)
	if err != nil {
		return err
	}
	mine := map[string]bool{}
	for _, a := range appIDs {
		mine[a] = true
	}
	for _, id := range ids {
		var clash error
		err := im.Pool.With(ctx, id, func(c context.Context) error {
			rows, err := im.Pool.DB().Read.QueryContext(c, `SELECT id FROM apps`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var a string
				if err := rows.Scan(&a); err != nil {
					return err
				}
				if mine[a] {
					clash = fmt.Errorf("%w: %s", ErrAppIDCollision, a)
				}
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
		if clash != nil {
			return clash
		}
	}
	return nil
}

func columnValues2(ctx context.Context, d *db.DB, q string, args ...any) ([]string, error) {
	rows, err := d.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// register cria (ou refaz) o tenant em provisioning com o endereço principal.
func (im *Importer) register(ctx context.Context, id, name, slug, host string) error {
	tx, err := im.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := im.now().UTC().Format(time.RFC3339Nano)
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`DELETE FROM tenant_hosts WHERE tenant_id = ?`, []any{id}},
		{`INSERT INTO tenants (id, slug, name, state, legacy_keys, legacy_sessions, created_at, created_by) VALUES (?, ?, ?, 'provisioning', 0, 0, ?, 'importação')
		  ON CONFLICT(id) DO UPDATE SET slug = excluded.slug, name = excluded.name, state = 'provisioning'`, []any{id, slug, name, now}},
		{`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, []any{host, id, now}},
	} {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return platform.ErrSlugTaken
			}
			return err
		}
	}
	return tx.Commit()
}

// copyDB copia o banco da origem para o tenant.db do destino (VACUUM INTO num arquivo parcial, conferido e só então renomeado).
func (im *Importer) copyDB(ctx context.Context, sdb *platformdb.Source, id string, step func(string) error) error {
	final := im.Pool.Path(id)
	im.Pool.Forget(id)
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return err
	}
	partial := final + ".partial"
	for _, f := range []string{final, final + "-wal", final + "-shm", partial} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := sdb.ExecContext(ctx, `VACUUM INTO ?`, partial); err != nil {
		return fmt.Errorf("copiar o banco da origem: %w", err)
	}
	if err := step("copy"); err != nil {
		return err
	}
	if err := platformdb.VerifyCopy(ctx, sdb, partial); err != nil {
		_ = os.Remove(partial)
		return err
	}
	if err := step("verify"); err != nil {
		return err
	}
	return os.Rename(partial, final)
}

// finish remove as sessões herdadas (o cookie é do host e o host mudou) e ativa o tenant.
func (im *Importer) finish(ctx context.Context, id string) error {
	tctx := orgctx.With(ctx, id)
	if _, err := im.Pool.DB().Write.ExecContext(tctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	if _, err := im.Pool.DB().Write.ExecContext(tctx, `DELETE FROM window_sessions`); err != nil {
		return err
	}
	if _, err := im.Plat.Write.ExecContext(ctx, `UPDATE tenants SET state = 'active' WHERE id = ?`, id); err != nil {
		return err
	}
	return nil
}
