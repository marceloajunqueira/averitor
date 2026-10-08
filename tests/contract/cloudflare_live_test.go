package contract

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/providers/access/cloudflare"
)

// Roda contra uma conta Cloudflare real e só quando CRAFTERO_CF_TOKEN, CRAFTERO_CF_ACCOUNT e CRAFTERO_CF_HOST estão definidas;
// cria uma aplicação de teste no host e a remove no fim.
func TestCloudflareAccessLive(t *testing.T) {
	token, account, host := os.Getenv("CRAFTERO_CF_TOKEN"), os.Getenv("CRAFTERO_CF_ACCOUNT"), os.Getenv("CRAFTERO_CF_HOST")
	if token == "" || account == "" || host == "" {
		t.Skip("defina CRAFTERO_CF_TOKEN, CRAFTERO_CF_ACCOUNT e CRAFTERO_CF_HOST para rodar contra o Cloudflare")
	}
	raw, _ := json.Marshal(map[string]string{"accountId": account, "sessionDuration": "1h"})
	p, err := cloudflare.New(providers.Config{Name: "cf", Token: token, Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	spec := providers.AccessSpec{Name: "Craftero: teste", Host: host, Emails: []string{"a@example.com", "b@example.com"}}
	cur, err := p.Ensure(ctx, spec, providers.RemoteAccess{})
	if err != nil {
		t.Fatalf("Ensure (cria): %v", err)
	}
	t.Cleanup(func() {
		if err := p.Remove(ctx, cur); err != nil {
			t.Errorf("Remove: %v", err)
		}
	})
	if cur.AppID == "" || cur.PolicyID == "" {
		t.Fatalf("ids vazios: %+v", cur)
	}
	again, err := p.Ensure(ctx, spec, cur)
	if err != nil || again != cur {
		t.Fatalf("Ensure repetido deve ser idempotente: %+v %v", again, err)
	}
	spec.Public = true
	if again, err = p.Ensure(ctx, spec, cur); err != nil || again.AppID != cur.AppID {
		t.Fatalf("Ensure (público): %+v %v", again, err)
	}
	spec.Public, spec.Emails = false, nil
	if _, err = p.Ensure(ctx, spec, cur); err != nil {
		t.Fatalf("Ensure (sem e-mails): %v", err)
	}
	// o app foi removido por fora: o próximo Ensure recria
	if err := p.Remove(ctx, cur); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	spec.Emails = []string{"c@example.com"}
	if cur, err = p.Ensure(ctx, spec, cur); err != nil || cur.AppID == "" {
		t.Fatalf("Ensure depois de remover: %+v %v", cur, err)
	}
}
