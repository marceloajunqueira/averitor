package platformdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/averitor/averitor/internal/db"
)

// Nomes usados pela migração da instalação anterior à spec 004.
const (
	LegacyFile   = "averitor.db"
	LegacyBackup = "averitor.db.pre-004"
	markerKey    = "legacy_migrated"
)

// ErrMultipleOrgs é devolvido quando o banco anterior tem mais de uma organização: a instalação antiga só atende uma, então
// mais de uma é um arranjo manual que esta migração não sabe dividir sozinha.
var ErrMultipleOrgs = errors.New("o banco anterior tem mais de uma organização; separe-as antes de atualizar")

// LegacyOptions configura MigrateLegacy.
type LegacyOptions struct {
	DataDir   string
	PublicURL string
	// Step, quando definido, é chamado ao fim de cada passo ("copy", "verify", "register", "rename"); um erro devolvido
	// interrompe a migração naquele ponto (usado nos testes para simular quedas).
	Step func(step string) error
}

// LegacyResult descreve o que a migração fez; Migrated é falso quando não havia nada a fazer.
type LegacyResult struct {
	Migrated bool
	TenantID string
	Slug     string
	Backup   string
}

// MigrateLegacy converte a instalação anterior (um averitor.db com uma organização) para o formato da spec 004, sem ação
// manual e sem apagar nada: o banco vira tenants/<orgId>/tenant.db (cópia consistente por VACUUM INTO), o tenant é registrado
// como `legacy` em platform.db, e o original passa a se chamar averitor.db.pre-004. É idempotente e retomável: uma queda em
// qualquer passo deixa o averitor.db intacto até a renomeação final, e a próxima subida refaz.
func MigrateLegacy(ctx context.Context, opt LegacyOptions) (*LegacyResult, error) {
	step := func(name string) error {
		if opt.Step != nil {
			return opt.Step(name)
		}
		return nil
	}
	legacy := filepath.Join(opt.DataDir, LegacyFile)
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return &LegacyResult{}, nil
	} else if err != nil {
		return nil, err
	}

	src, err := sql.Open("sqlite", "file:"+legacy+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer src.Close()
	orgs, err := readOrgs(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("ler as organizações do banco anterior: %w", err)
	}
	switch len(orgs) {
	case 0:
		return nil, errors.New("o banco anterior não tem organização; remova ou mova o averitor.db para criar uma instalação nova")
	case 1:
	default:
		return nil, ErrMultipleOrgs
	}
	orgID := orgs[0]

	plat, err := Open(ctx, opt.DataDir)
	if err != nil {
		return nil, fmt.Errorf("abrir platform.db: %w", err)
	}
	defer plat.Close()

	tenantDir := filepath.Join(opt.DataDir, "tenants", orgID)
	final := filepath.Join(tenantDir, "tenant.db")
	res := &LegacyResult{TenantID: orgID, Backup: filepath.Join(opt.DataDir, LegacyBackup)}

	var done string
	_ = plat.Read.QueryRowContext(ctx, `SELECT value FROM install_meta WHERE key = ?`, markerKey).Scan(&done)
	if done != "" {
		// passos 1 a 3 já concluídos numa subida anterior; só falta a renomeação
		if _, err := os.Stat(final); err != nil {
			return nil, fmt.Errorf("a migração anterior ficou incompleta e o tenant.db sumiu: %w", err)
		}
	} else {
		if err := copyLegacy(ctx, src, tenantDir, final, step); err != nil {
			return nil, err
		}
		slug, host := DeriveSlugHost(opt.PublicURL)
		res.Slug = slug
		if err := register(ctx, plat, orgID, slug, host, final); err != nil {
			return nil, err
		}
		if err := step("register"); err != nil {
			return nil, err
		}
	}
	if res.Slug == "" {
		_ = plat.Read.QueryRowContext(ctx, `SELECT slug FROM tenants WHERE id = ?`, orgID).Scan(&res.Slug)
	}

	_ = src.Close()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		from := legacy + suffix
		if _, err := os.Stat(from); err != nil {
			continue
		}
		if err := os.Rename(from, filepath.Join(opt.DataDir, LegacyBackup)+suffix); err != nil {
			return nil, fmt.Errorf("guardar o banco anterior como %s: %w", LegacyBackup, err)
		}
	}
	if err := step("rename"); err != nil {
		return nil, err
	}
	res.Migrated = true
	return res, nil
}

func readOrgs(ctx context.Context, d *sql.DB) ([]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT id FROM orgs ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// copyLegacy copia o banco para tenantDir/tenant.db: VACUUM INTO um arquivo parcial, confere a integridade e as contagens de
// todas as tabelas, e só então troca o nome (a cópia nunca aparece pela metade).
func copyLegacy(ctx context.Context, src *sql.DB, tenantDir, final string, step func(string) error) error {
	if err := os.MkdirAll(tenantDir, 0o750); err != nil {
		return err
	}
	partial := final + ".partial"
	// restos de uma tentativa interrompida
	for _, f := range []string{final, final + "-wal", final + "-shm", partial} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := src.ExecContext(ctx, `VACUUM INTO ?`, partial); err != nil {
		return fmt.Errorf("copiar o banco anterior: %w", err)
	}
	if err := step("copy"); err != nil {
		return err
	}
	if err := verifyCopy(ctx, src, partial); err != nil {
		_ = os.Remove(partial)
		return err
	}
	if err := step("verify"); err != nil {
		return err
	}
	return os.Rename(partial, final)
}

// Source é o banco de uma instalação de origem, aberto só para leitura (importação de instalações). Fica aqui porque só este
// pacote e o db lidam com bancos SQLite diretamente.
type Source struct{ *sql.DB }

// OpenSource abre o banco da origem sem escrever nada ao lado dele (immutable: sem -shm nem bloqueios). A origem precisa estar
// parada; quem chama confere que não há dados pendentes no -wal.
func OpenSource(path string) (*Source, error) {
	d, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	return &Source{d}, nil
}

// VerifyCopy confere a integridade de uma cópia do banco e se todas as tabelas têm as mesmas contagens do original.
func VerifyCopy(ctx context.Context, src *Source, copyPath string) error {
	return verifyCopy(ctx, src.DB, copyPath)
}

func verifyCopy(ctx context.Context, src *sql.DB, copyPath string) error {
	cp, err := sql.Open("sqlite", "file:"+copyPath+"?mode=ro")
	if err != nil {
		return err
	}
	defer cp.Close()
	var res string
	if err := cp.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil || res != "ok" {
		return fmt.Errorf("a cópia do banco não passou na verificação de integridade: %q %v", res, err)
	}
	rows, err := src.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, n)
	}
	rows.Close()
	for _, t := range tables {
		q := `SELECT COUNT(1) FROM "` + strings.ReplaceAll(t, `"`, `""`) + `"`
		var a, b int
		if err := src.QueryRowContext(ctx, q).Scan(&a); err != nil {
			return err
		}
		if err := cp.QueryRowContext(ctx, q).Scan(&b); err != nil {
			return err
		}
		if a != b {
			return fmt.Errorf("a cópia difere do original na tabela %s: %d linhas contra %d", t, b, a)
		}
	}
	return nil
}

// register grava o tenant `legacy`, o endereço principal, o modo e a marca de conclusão, tudo em uma transação.
func register(ctx context.Context, plat *db.DB, orgID, slug, host, tenantFile string) error {
	var schema string
	if cp, err := sql.Open("sqlite", "file:"+tenantFile+"?mode=ro"); err == nil {
		_ = cp.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), '') FROM schema_migrations`).Scan(&schema)
		cp.Close()
	}
	tx, err := plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := db.Now()
	stmts := []struct {
		q    string
		args []any
	}{
		{`INSERT OR REPLACE INTO tenants (id, slug, name, state, legacy_keys, legacy_sessions, schema_version, created_at, created_by)
		  VALUES (?, ?, ?, 'active', 1, 1, ?, COALESCE((SELECT created_at FROM tenants WHERE id = ?), ?), 'migração')`,
			[]any{orgID, slug, tenantName(ctx, tenantFile), schema, orgID, now}},
		{`INSERT OR REPLACE INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, []any{host, orgID, now}},
		{`INSERT OR IGNORE INTO install_meta (key, value) VALUES ('mode', 'standalone')`, nil},
		{`INSERT OR REPLACE INTO install_meta (key, value) VALUES (?, ?)`, []any{markerKey, now}},
	}
	for _, s := range stmts {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func tenantName(ctx context.Context, tenantFile string) string {
	cp, err := sql.Open("sqlite", "file:"+tenantFile+"?mode=ro")
	if err != nil {
		return "Averitor"
	}
	defer cp.Close()
	var n string
	if err := cp.QueryRowContext(ctx, `SELECT name FROM orgs ORDER BY created_at LIMIT 1`).Scan(&n); err != nil || n == "" {
		return "Averitor"
	}
	return n
}

var slugClean = regexp.MustCompile(`[^a-z0-9-]+`)

// DeriveSlugHost tira o slug e o host (sem porta) do endereço público: "https://averitor.acme.com:8080" → ("averitor", "averitor.acme.com").
func DeriveSlugHost(publicURL string) (slug, host string) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Hostname() == "" {
		return "principal", "localhost"
	}
	host = strings.ToLower(u.Hostname())
	slug = strings.ToLower(strings.SplitN(host, ".", 2)[0])
	slug = strings.Trim(slugClean.ReplaceAllString(slug, "-"), "-")
	if len(slug) < 3 {
		slug = "principal"
	}
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	return slug, host
}
