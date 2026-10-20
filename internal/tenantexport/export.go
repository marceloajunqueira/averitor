package tenantexport

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/secrets"
)

// FormatVersion é a versão do formato do pacote de exportação.
const FormatVersion = 1

// Nomes dos arquivos do pacote.
const (
	manifestName = "manifest.json"
	dbName       = "tenant.db"
)

// TenantInfo identifica o tenant exportado.
type TenantInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Manifest descreve o pacote: o que ele contém e como conferi-lo.
type Manifest struct {
	Format        int         `json:"format"`
	SchemaVersion string      `json:"schemaVersion"`
	Tenant        TenantInfo  `json:"tenant"`
	CreatedAt     string      `json:"createdAt"`
	Secrets       []SecretRef `json:"secrets"` // segredos que existiam e foram zerados: precisam ser recadastrados
	SHA256        string      `json:"sha256"`  // do tenant.db
	// Workspaces é sempre falso: os arquivos de trabalho dos ambientes não vão no pacote (ficam no repositório de código).
	Workspaces bool `json:"workspaces"`
}

// Export grava em w o pacote (.tar.gz com manifest.json e tenant.db) do tenant. O banco é copiado por VACUUM INTO, sem parar
// o tenant, e as colunas cifradas e as sessões são zeradas na cópia: nenhum segredo e nenhuma sessão sai no pacote. O banco do
// tenant em uso não é alterado.
func Export(ctx context.Context, pool *db.Pool, tenantID, slug string, w io.Writer) (*Manifest, error) {
	tmp, err := os.MkdirTemp(filepath.Dir(filepath.Dir(filepath.Dir(pool.Path(tenantID)))), ".export-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	copyPath := filepath.Join(tmp, dbName)

	m := &Manifest{Format: FormatVersion, CreatedAt: time.Now().UTC().Format(time.RFC3339), Secrets: []SecretRef{}, Tenant: TenantInfo{ID: tenantID, Slug: slug}}
	err = pool.With(ctx, tenantID, func(c context.Context) error {
		d := pool.DB()
		if _, err := d.Write.ExecContext(c, `VACUUM INTO ?`, copyPath); err != nil {
			return fmt.Errorf("copiar o banco do tenant: %w", err)
		}
		return d.Read.QueryRowContext(c, `SELECT name FROM orgs LIMIT 1`).Scan(&m.Tenant.Name)
	})
	if err != nil {
		return nil, err
	}
	if err := scrub(ctx, copyPath, m); err != nil {
		return nil, err
	}
	sum, size, err := hashFile(copyPath)
	if err != nil {
		return nil, err
	}
	m.SHA256 = sum
	manifest, _ := json.MarshalIndent(m, "", "  ")

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := addBytes(tw, manifestName, manifest); err != nil {
		return nil, err
	}
	f, err := os.Open(copyPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := tw.WriteHeader(&tar.Header{Name: dbName, Mode: 0o600, Size: size, ModTime: time.Now()}); err != nil {
		return nil, err
	}
	if _, err := io.Copy(tw, f); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return m, nil
}

// scrub zera, na cópia, os segredos e as sessões, e registra no manifesto o que existia.
func scrub(ctx context.Context, path string, m *Manifest) error {
	cp, err := db.Open(ctx, path)
	if err != nil {
		return fmt.Errorf("abrir a cópia do banco: %w", err)
	}
	// a cópia tem o mesmo esquema; o último registro de migração é a versão do esquema
	_ = cp.Read.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), '') FROM schema_migrations`).Scan(&m.SchemaVersion)
	tctx := orgctx.With(ctx, m.Tenant.ID)
	for _, col := range secrets.Inventory {
		rows, err := readSecretColumn(tctx, cp.Read, col)
		if err != nil {
			_ = cp.Close()
			return fmt.Errorf("%s.%s: %w", col.Table, col.Column, err)
		}
		for _, r := range rows {
			m.Secrets = append(m.Secrets, SecretRef{Table: col.Table, Column: col.Column, Key: keyString(r.keys)})
		}
		blank := "NULL"
		if !col.Nullable {
			blank = "x''"
		}
		if _, err := cp.Write.ExecContext(tctx, fmt.Sprintf(`UPDATE %s SET %s = %s WHERE %s IS NOT NULL`, col.Table, col.Column, blank, col.Column)); err != nil {
			_ = cp.Close()
			return err
		}
	}
	for _, t := range []string{"sessions", "window_sessions", "workspace_locks"} {
		if _, err := cp.Write.ExecContext(tctx, `DELETE FROM `+t); err != nil {
			_ = cp.Close()
			return err
		}
	}
	// o estado dos ambientes não existe na instalação de destino: todos voltam parados
	if _, err := cp.Write.ExecContext(tctx, `UPDATE workspaces SET state = 'stopped', container_id = NULL, network_name = NULL WHERE state != 'stopped'`); err != nil {
		_ = cp.Close()
		return err
	}
	if _, err := cp.Write.ExecContext(tctx, `VACUUM`); err != nil {
		_ = cp.Close()
		return err
	}
	return cp.Close()
}

func hashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}

func addBytes(tw *tar.Writer, name string, b []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: time.Now()}); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

// safeName rejeita nomes de arquivo do pacote que não sejam os dois esperados (sem caminhos nem ".." ).
func safeName(n string) bool {
	return (n == manifestName || n == dbName) && !strings.ContainsAny(n, `/\`)
}
