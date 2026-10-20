package platform

import (
	"bytes"
	"context"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db/legacyfixture"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/secrets"
)

func TestResealMovesLegacySecretsToTheTenantKeyWithoutLosingAny(t *testing.T) {
	dir := t.TempDir()
	master := bytes.Repeat([]byte{3}, 32)
	inst := legacyfixture.Build(t, dir, master)
	cfg := &config.Config{DataDir: dir, PublicURL: "https://averitor.acme.com", SecretKey: master, TenantDBOpen: 16}
	ctx := context.Background()
	rt, err := Boot(ctx, cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	tctx := orgctx.With(ctx, rt.TenantID)

	if !rt.LegacyKeys(rt.TenantID) {
		t.Fatal("o tenant migrado deve começar com a marca de segredos antigos")
	}
	keys := aikeys.New(rt.DB, rt.Sealer, nil)
	if _, got, err := keys.Resolve(tctx, rt.TenantID, inst.AIKeyID); err != nil || got != legacyfixture.Secret {
		t.Fatalf("antes da reselagem a chave antiga já abre: %q %v", got, err)
	}

	var raw []byte
	if err := rt.DB.Read.QueryRowContext(tctx, `SELECT api_key_enc FROM ai_keys WHERE id = ?`, inst.AIKeyID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !rt.Keyring.NeedsReseal(tctx, rt.TenantID, raw) {
		t.Fatal("o valor da instalação anterior deve precisar de reselagem")
	}

	res, err := ResealTenant(ctx, rt.DB, rt.Keyring, rt.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Resealed != 3 || res.Unreadable != 0 { // duas conexões e uma chave de IA
		t.Fatalf("resultado = %+v", res)
	}
	if err := rt.DB.Read.QueryRowContext(tctx, `SELECT api_key_enc FROM ai_keys WHERE id = ?`, inst.AIKeyID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	pure, _ := secrets.New(master)
	if _, err := pure.Open(ctx, raw); err == nil {
		t.Error("depois da reselagem a chave mestra pura não pode mais abrir o valor")
	}
	if _, err := rt.Keyring.Tenant(rt.TenantID, false).Open(ctx, raw); err != nil {
		t.Errorf("a chave do tenant deve abrir o valor: %v", err)
	}
	if _, got, err := keys.Resolve(tctx, rt.TenantID, inst.AIKeyID); err != nil || got != legacyfixture.Secret {
		t.Errorf("a chave de IA segue abrindo pelo serviço: %q %v", got, err)
	}

	again, err := ResealTenant(ctx, rt.DB, rt.Keyring, rt.TenantID)
	if err != nil || again.Resealed != 0 {
		t.Errorf("segunda passada = %+v %v (idempotente)", again, err)
	}
}

func TestResealLegacyClearsTheMarkAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	master := bytes.Repeat([]byte{3}, 32)
	legacyfixture.Build(t, dir, master)
	cfg := &config.Config{DataDir: dir, PublicURL: "https://averitor.acme.com", SecretKey: master, TenantDBOpen: 16}
	ctx := context.Background()
	rt, err := Boot(ctx, cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.ResealLegacy(ctx); err != nil {
		t.Fatal(err)
	}
	if rt.LegacyKeys(rt.TenantID) {
		t.Error("a marca deveria ter sido limpa")
	}
	_ = rt.Close()

	again, err := Boot(ctx, cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if again.LegacyKeys(again.TenantID) {
		t.Error("a marca limpa deve persistir depois de reiniciar")
	}
	tctx := orgctx.With(ctx, again.TenantID)
	var raw []byte
	if err := again.DB.Read.QueryRowContext(tctx, `SELECT api_key_enc FROM ai_keys`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Sealer.Open(tctx, raw); err != nil {
		t.Errorf("sem a marca, o valor regravado abre pela chave do tenant: %v", err)
	}
}
