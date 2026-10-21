package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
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

func TestTenantResyncWebhooksReportsAppsItCouldNotReach(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	srcKey := bytes.Repeat([]byte{0x11}, 32)
	legacyfixture.Build(t, srcDir, srcKey)
	dst := t.TempDir()
	env := tenantEnv(dst, "multi-tenant")
	var out bytes.Buffer
	if err := runTenant(ctx, []string{"import-installation", "--source-data", srcDir, "--slug", "filial", "--no-copy-workspaces"}, &out, env); err != nil {
		t.Fatal(err)
	}
	// os provedores do fixture não têm endereço alcançável: nada quebra, e cada app aparece como pendente
	out.Reset()
	if err := runTenant(ctx, []string{"resync-webhooks", "--slug", "filial"}, &out, env); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Done    int
		Pending []string
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res.Done != 0 || len(res.Pending) != 3 {
		t.Fatalf("resultado = %s %v", out.String(), err)
	}
	for _, p := range res.Pending {
		if strings.Contains(p, "token-gitea-legado") {
			t.Fatal("o relatório não pode conter segredos")
		}
	}
	if err := runTenant(ctx, []string{"resync-webhooks", "--slug", "nao-existe"}, &out, env); err == nil || !strings.Contains(err.Error(), "não há tenant ativo") {
		t.Errorf("slug inexistente: %v", err)
	}
}

func TestTenantExportAndImportCommandsRoundTripAStandaloneInstall(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	inst := legacyfixture.Build(t, srcDir, bytes.Repeat([]byte{0x11}, 32))
	envSrc := tenantEnv(srcDir, "")
	cfg, err := config.Load(envSrc)
	if err != nil {
		t.Fatal(err)
	}
	// a subida converte a instalação anterior (como numa atualização) e deixa o tenant único pronto
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	rt.Close()

	pkg := filepath.Join(t.TempDir(), "acme.tar.gz")
	var out bytes.Buffer
	if err := runTenant(ctx, []string{"export", "--out", pkg}, &out, envSrc); err != nil {
		t.Fatal(err)
	}
	var man struct {
		Format  int
		Secrets []any
		Tenant  struct{ ID string }
	}
	if err := json.Unmarshal(out.Bytes(), &man); err != nil || man.Format != 1 || man.Tenant.ID != inst.OrgID || len(man.Secrets) < 3 {
		t.Fatalf("manifesto = %s %v", out.String(), err)
	}
	if fi, err := os.Stat(pkg); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("o pacote deve ficar só do dono: %v %v", fi, err)
	}
	if err := runTenant(ctx, []string{"export", "--out", pkg}, &out, envSrc); err == nil {
		t.Error("não pode sobrescrever um pacote existente")
	}
	raw, _ := os.ReadFile(pkg)
	if bytes.Contains(raw, []byte(legacyfixture.Secret)) {
		t.Fatal("o pacote tem segredo")
	}

	dst := t.TempDir()
	out.Reset()
	if err := runTenant(ctx, []string{"import", pkg}, &out, tenantEnv(dst, "")); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		TenantID       string
		Host           string
		ResecretNeeded []any
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep.TenantID != inst.OrgID || len(rep.ResecretNeeded) != len(man.Secrets) {
		t.Fatalf("importação = %s %v", out.String(), err)
	}
	if err := runTenant(ctx, []string{"import", pkg}, &out, tenantEnv(dst, "")); err == nil || !strings.Contains(err.Error(), "nova e vazia") {
		t.Errorf("segunda importação: %v", err)
	}
	if err := runTenant(ctx, []string{"import"}, &out, tenantEnv(dst, "")); err == nil || !strings.Contains(err.Error(), "uso:") {
		t.Errorf("sem arquivo: %v", err)
	}
}

func TestConvertCommandValidatesTheCentralLoginBeforeChangingAnything(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacyfixture.Build(t, dir, bytes.Repeat([]byte{0x11}, 32))
	env := tenantEnv(dir, "")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	rt.Close()
	loginFile := filepath.Join(t.TempDir(), "login.json")
	if err := os.WriteFile(loginFile, []byte(`{"issuer":"https://idp.exemplo.com","clientId":"central","clientSecret":"s3gredo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--central-url", "https://admin.exemplo.com", "--slug", "matriz", "--by", "root@exemplo.com", "--login-provider", loginFile}

	var out bytes.Buffer
	if err := runConvert(ctx, append(args, "--dry-run"), &out, env); err != nil {
		t.Fatal(err)
	}
	var rep struct {
		DryRun      bool
		NewHost     string
		SuperAdmins []string
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || !rep.DryRun || rep.NewHost != "matriz.exemplo.com" || len(rep.SuperAdmins) == 0 {
		t.Fatalf("dry-run = %s %v", out.String(), err)
	}
	if strings.Contains(out.String(), "s3gredo") {
		t.Fatal("o relatório não pode conter o segredo do login")
	}
	// um login da central que não responde trava a conversão de verdade antes de qualquer gravação
	badLogin := filepath.Join(t.TempDir(), "ruim.json")
	if err := os.WriteFile(badLogin, []byte(`{"issuer":"http://127.0.0.1:1","clientId":"central","clientSecret":"s3gredo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := []string{"--central-url", "https://admin.exemplo.com", "--slug", "matriz", "--by", "root@exemplo.com", "--login-provider", badLogin}
	if err := runConvert(ctx, bad, &out, env); !errors.Is(err, platform.ErrLoginNotTested) {
		t.Fatalf("a conversão com login que não responde deve ser recusada: %v", err)
	}
	if err := runConvert(ctx, []string{"--slug", "x"}, &out, env); err == nil || !strings.Contains(err.Error(), "uso:") {
		t.Errorf("sem argumentos: %v", err)
	}
	// a instalação segue standalone e sobe normalmente
	rt, err = platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || rt.Mode != platform.Standalone {
		t.Fatalf("a instalação deveria seguir standalone: %v", err)
	}
	rt.Close()
}

func TestTenantCommandUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"outro"}, {"import-installation"}, {"import-installation", "--slug", "x"}} {
		if err := runTenant(context.Background(), args, &bytes.Buffer{}, tenantEnv(t.TempDir(), "")); err == nil || !strings.Contains(err.Error(), "uso:") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
