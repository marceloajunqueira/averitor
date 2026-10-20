package integration

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/users"
)

// TestUpgradeFromTheLegacyInstallKeepsLoginSessionsAndSecrets é o Cenário 1 do quickstart da spec 004: uma instalação
// anterior (um averitor.db) sobe na versão nova sem nenhuma ação manual, no modo standalone, e a pessoa não percebe nada:
// as sessões abertas continuam valendo, os dados e os segredos continuam lá e o banco original fica guardado.
func TestUpgradeFromTheLegacyInstallKeepsLoginSessionsAndSecrets(t *testing.T) {
	dir := t.TempDir()
	master := bytes.Repeat([]byte{6}, 32)
	inst := legacyfixture.Build(t, dir, master)
	ctx := context.Background()

	// uma sessão aberta pela versão anterior, no banco único
	old, err := db.Open(ctx, inst.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	cookie, _, err := auth.NewSessions(old, master, time.Hour).Create(ctx, inst.AdminID, "navegador")
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	cfg := &config.Config{DataDir: dir, PublicURL: "https://averitor.acme.com", SecretKey: master, TenantDBOpen: 16, BootstrapAdminEmail: "admin@acme.com"}
	rt, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	if rt.Mode != platform.Standalone || rt.TenantID != inst.OrgID || !rt.Legacy.Migrated {
		t.Fatalf("modo=%s tenant=%s (esperava %s) migrado=%v", rt.Mode, rt.TenantID, inst.OrgID, rt.Legacy.Migrated)
	}
	if _, err := os.Stat(filepath.Join(dir, "averitor.db.pre-004")); err != nil {
		t.Errorf("o banco anterior deveria ficar guardado: %v", err)
	}
	if _, err := os.Stat(inst.DBPath); err == nil {
		t.Error("o averitor.db não deveria continuar no lugar")
	}

	tctx := orgctx.With(ctx, rt.TenantID)
	sessions := auth.NewSessions(rt.DB, master, time.Hour).WithKeyFunc(rt.SessionKey)
	if got, err := sessions.Lookup(tctx, cookie); err != nil || got != inst.AdminID {
		t.Fatalf("a sessão aberta antes da atualização deveria continuar valendo: %q %v", got, err)
	}
	if admin, err := users.New(rt.DB).GetByEmail(tctx, rt.TenantID, "admin@acme.com"); err != nil || admin.ID != inst.AdminID {
		t.Errorf("o admin deveria continuar o mesmo: %v", err)
	}
	if _, got, err := aikeys.New(rt.DB, rt.Sealer, nil).Resolve(tctx, rt.TenantID, inst.AIKeyID); err != nil || got != legacyfixture.Secret {
		t.Errorf("a chave de IA cifrada com a chave mestra pura deveria abrir: %q %v", got, err)
	}

	// a tarefa em segundo plano regrava os segredos sem perder nenhum e sem derrubar as sessões
	if err := rt.ResealLegacy(ctx); err != nil {
		t.Fatal(err)
	}
	if rt.LegacyKeys(rt.TenantID) {
		t.Error("depois da reselagem a marca de segredos antigos deveria sumir")
	}
	if _, got, err := aikeys.New(rt.DB, rt.Sealer, nil).Resolve(tctx, rt.TenantID, inst.AIKeyID); err != nil || got != legacyfixture.Secret {
		t.Errorf("a chave de IA deveria abrir depois da reselagem: %q %v", got, err)
	}
	if got, err := sessions.Lookup(tctx, cookie); err != nil || got != inst.AdminID {
		t.Errorf("a reselagem não pode derrubar as sessões: %q %v", got, err)
	}

	// reiniciar não refaz nada e não perde nada
	_ = rt.Close()
	again, err := platform.Boot(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.Legacy.Migrated || again.TenantID != inst.OrgID {
		t.Errorf("segunda subida: migrado=%v tenant=%s", again.Legacy.Migrated, again.TenantID)
	}
	var n int
	if err := again.DB.Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM apps`).Scan(&n); err != nil || n != len(inst.AppIDs) {
		t.Errorf("apps depois de reiniciar = %d, %v", n, err)
	}
}
