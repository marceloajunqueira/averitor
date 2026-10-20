package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

func tenantEnv(dataDir, mode string) func(string) string {
	m := map[string]string{
		"PUBLIC_URL": "https://central.exemplo.com", "BOOTSTRAP_ADMIN_EMAIL": "root@exemplo.com", "DATA_DIR": dataDir,
		"SECRET_KEY":  base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x77}, 32)),
		"OIDC_ISSUER": "https://idp.exemplo.com", "OIDC_CLIENT_ID": "id", "OIDC_CLIENT_SECRET": "s",
		"TENANT_DOMAIN": "exemplo.com", "AVERITOR_MODE": mode,
	}
	return func(k string) string { return m[k] }
}

func TestTenantImportInstallationCommand(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	srcKey := bytes.Repeat([]byte{0x11}, 32)
	inst := legacyfixture.Build(t, srcDir, srcKey)
	keyFile := filepath.Join(t.TempDir(), "chave")
	if err := os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(srcKey)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	args := []string{"import-installation", "--source-data", srcDir, "--slug", "filial", "--source-secret-key-file", keyFile}

	var out bytes.Buffer
	if err := runTenant(ctx, args, &out, tenantEnv(dst, "standalone")); err == nil || !strings.Contains(err.Error(), "standalone") {
		t.Fatalf("destino standalone deve ser recusado: %v", err)
	}
	dst = t.TempDir()
	out.Reset()
	if err := runTenant(ctx, append(args, "--dry-run"), &out, tenantEnv(dst, "multi-tenant")); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		DryRun         bool
		Resealed       int
		ResecretNeeded []any
		Host           string
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || !rep.DryRun || rep.Host != "filial.exemplo.com" || rep.Resealed < 3 {
		t.Fatalf("dry-run = %s %v", out.String(), err)
	}
	if strings.Contains(out.String(), "token-gitea-legado") || strings.Contains(out.String(), legacyfixture.Secret) {
		t.Fatal("o relatório não pode conter segredos")
	}

	out.Reset()
	if err := runTenant(ctx, args, &out, tenantEnv(dst, "multi-tenant")); err != nil {
		t.Fatal(err)
	}
	plat, err := platformdb.Open(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer plat.Close()
	var state string
	if err := plat.Read.QueryRow(`SELECT state FROM tenants WHERE id = ?`, inst.OrgID).Scan(&state); err != nil || state != "active" {
		t.Fatalf("tenant = %q %v", state, err)
	}
	pool := db.NewPool(dst, db.PoolOptions{})
	defer pool.Close()
	kr, _ := secrets.NewKeyring(bytes.Repeat([]byte{0x77}, 32))
	var enc []byte
	if err := pool.DB().Read.QueryRowContext(orgctx.With(ctx, inst.OrgID), `SELECT api_key_enc FROM ai_keys`).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if p, err := kr.Tenant(inst.OrgID, false).Open(ctx, enc); err != nil || string(p) != legacyfixture.Secret {
		t.Errorf("segredo = %q %v", p, err)
	}
}

func TestTenantCommandUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"outro"}, {"import-installation"}, {"import-installation", "--slug", "x"}} {
		if err := runTenant(context.Background(), args, &bytes.Buffer{}, tenantEnv(t.TempDir(), "")); err == nil || !strings.Contains(err.Error(), "uso:") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
