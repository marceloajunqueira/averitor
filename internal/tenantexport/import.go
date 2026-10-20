package tenantexport

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
)

// Erros da importação de pacote; todos acontecem antes de qualquer gravação.
var (
	ErrNotEmpty        = errors.New("esta instalação já tem apps ou pessoas; o pacote só pode ser importado numa instalação standalone nova e vazia")
	ErrNotStandalone   = errors.New("o pacote só pode ser importado numa instalação standalone")
	ErrBadPackage      = errors.New("pacote inválido ou corrompido")
	ErrPackageFormat   = errors.New("versão do formato do pacote incompatível")
	ErrPackageNewer    = errors.New("o esquema do pacote é mais novo que o desta instalação; atualize o Averitor primeiro")
	ErrPackageChecksum = errors.New("o conteúdo do pacote não confere com o hash do manifesto")
)

// maxManifest limita o manifesto lido do pacote.
const maxManifest = 1 << 20

// PackageImporter importa um pacote de exportação numa instalação standalone nova.
type PackageImporter struct {
	Plat      *db.DB
	Pool      *db.Pool
	DataDir   string
	PublicURL string
	Now       func() time.Time
}

// PackageReport é o resultado da importação do pacote.
type PackageReport struct {
	TenantID       string         `json:"tenantId"`
	Name           string         `json:"name"`
	Slug           string         `json:"slug"`
	Host           string         `json:"host"`
	Counts         map[string]int `json:"counts"`
	ResecretNeeded []SecretRef    `json:"resecretNeeded"`
	Warnings       []string       `json:"warnings"`
}

// Import lê o pacote de r, confere formato, versão e hash, e cria nesta instalação o tenant único com os dados dele. Recusa
// instalações que já têm apps ou pessoas, e pacotes corrompidos ou de versão incompatível, sem alterar nada. Os segredos
// vieram zerados: o relatório os lista para o admin recadastrar.
func (pi *PackageImporter) Import(ctx context.Context, r io.Reader) (*PackageReport, error) {
	tmp, err := os.MkdirTemp(pi.DataDir, ".import-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	man, dbPath, err := unpack(r, tmp)
	if err != nil {
		return nil, err
	}
	if man.Format != FormatVersion {
		return nil, fmt.Errorf("%w: pacote %d, esta versão lê %d", ErrPackageFormat, man.Format, FormatVersion)
	}
	if sum, _, err := hashFile(dbPath); err != nil || sum != man.SHA256 {
		return nil, ErrPackageChecksum
	}
	if known := db.KnownMigrations(); len(known) > 0 && man.SchemaVersion > known[len(known)-1] {
		return nil, fmt.Errorf("%w: %s", ErrPackageNewer, man.SchemaVersion)
	}
	src, err := platformdb.OpenSource(dbPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPackage, err)
	}
	defer src.Close()
	orgID, orgName, err := readOrg(ctx, src)
	if err != nil || orgID != man.Tenant.ID {
		return nil, fmt.Errorf("%w: a organização do banco não confere com o manifesto", ErrBadPackage)
	}
	if err := platformdb.VerifyCopy(ctx, src, dbPath); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPackage, err)
	}

	stale, err := pi.checkEmpty(ctx, orgID)
	if err != nil {
		return nil, err
	}
	counts, _ := tableCounts(ctx, src)
	slug, host := platformdb.DeriveSlugHost(pi.PublicURL)

	// instalação nova que só criou o tenant vazio do primeiro boot: o pacote o substitui
	for _, id := range stale {
		pi.Pool.Forget(id)
		if err := os.RemoveAll(filepath.Dir(pi.Pool.Path(id))); err != nil {
			return nil, err
		}
		for _, q := range []string{`DELETE FROM tenant_hosts WHERE tenant_id = ?`, `DELETE FROM tenants WHERE id = ?`} {
			if _, err := pi.Plat.Write.ExecContext(ctx, q, id); err != nil {
				return nil, err
			}
		}
	}
	final := pi.Pool.Path(orgID)
	if err := os.RemoveAll(filepath.Dir(final)); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return nil, err
	}
	if err := os.Rename(dbPath, final); err != nil {
		return nil, err
	}
	now := pi.now()
	tx, err := pi.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, state, legacy_keys, legacy_sessions, created_at, created_by) VALUES (?, ?, ?, 'active', 0, 0, ?, 'importação de pacote')`, []any{orgID, slug, orgName, now}},
		{`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, []any{host, orgID, now}},
		{`INSERT OR IGNORE INTO install_meta (key, value) VALUES ('mode', 'standalone')`, nil},
	} {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := pi.Pool.Migrate(ctx, orgID); err != nil {
		return nil, fmt.Errorf("migrar o banco importado: %w", err)
	}
	rep := &PackageReport{TenantID: orgID, Name: orgName, Slug: slug, Host: host, Counts: counts, ResecretNeeded: man.Secrets, Warnings: []string{}}
	if len(rep.ResecretNeeded) > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d segredos (chaves de IA, credenciais das conexões, variáveis dos apps e tokens) vieram zerados no pacote e precisam ser recadastrados", len(rep.ResecretNeeded)))
	}
	rep.Warnings = append(rep.Warnings,
		"os arquivos de trabalho dos ambientes não vão no pacote: os apps são recuperados do repositório de código ao ligar",
		"cadastre o endereço de retorno do login desta instalação e recrie os webhooks de Git dos apps")
	return rep, nil
}

func (pi *PackageImporter) now() string {
	if pi.Now != nil {
		return pi.Now().UTC().Format(time.RFC3339Nano)
	}
	return db.Now()
}

// checkEmpty confere que a instalação é standalone e vazia. Devolve os ids de tenants vazios (criados no primeiro boot, sem
// pessoas nem apps) que o pacote deve substituir. Um tenant com dados, ou mais de um tenant, recusa a importação.
func (pi *PackageImporter) checkEmpty(ctx context.Context, incoming string) ([]string, error) {
	var mode string
	err := pi.Plat.Read.QueryRowContext(ctx, `SELECT value FROM install_meta WHERE key = 'mode'`).Scan(&mode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if mode == string(platform.MultiTenant) {
		return nil, ErrNotStandalone
	}
	rows, err := pi.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE state != 'removed'`)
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
	if len(ids) > 1 {
		return nil, ErrNotEmpty
	}
	for _, id := range ids {
		if id == incoming {
			return nil, fmt.Errorf("%w: este tenant já existe", ErrNotEmpty)
		}
		var users, apps int
		err := pi.Pool.With(ctx, id, func(c context.Context) error {
			d := pi.Pool.DB()
			if err := d.Read.QueryRowContext(c, `SELECT COUNT(1) FROM users`).Scan(&users); err != nil {
				return err
			}
			return d.Read.QueryRowContext(c, `SELECT COUNT(1) FROM apps`).Scan(&apps)
		})
		if err != nil {
			return nil, err
		}
		if users > 0 || apps > 0 {
			return nil, ErrNotEmpty
		}
	}
	return ids, nil
}

// unpack extrai manifest.json e tenant.db para dir; qualquer outro nome no pacote é recusado.
func unpack(r io.Reader, dir string) (*Manifest, string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrBadPackage, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var man *Manifest
	dbPath := ""
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", fmt.Errorf("%w: %v", ErrBadPackage, err)
		}
		if h.Typeflag != tar.TypeReg || !safeName(h.Name) {
			return nil, "", fmt.Errorf("%w: arquivo inesperado %q", ErrBadPackage, h.Name)
		}
		switch h.Name {
		case manifestName:
			var m Manifest
			if err := json.NewDecoder(io.LimitReader(tr, maxManifest)).Decode(&m); err != nil {
				return nil, "", fmt.Errorf("%w: manifesto ilegível", ErrBadPackage)
			}
			man = &m
		case dbName:
			dbPath = filepath.Join(dir, dbName)
			f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return nil, "", err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return nil, "", fmt.Errorf("%w: %v", ErrBadPackage, err)
			}
			if err := f.Close(); err != nil {
				return nil, "", err
			}
		}
	}
	if man == nil || dbPath == "" || strings.TrimSpace(man.SHA256) == "" {
		return nil, "", fmt.Errorf("%w: faltam arquivos no pacote", ErrBadPackage)
	}
	return man, dbPath, nil
}
