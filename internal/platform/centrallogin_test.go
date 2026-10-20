package platform

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/secrets"
)

type fakeProvider struct{ calls int }

func (f *fakeProvider) AuthCodeURL(s, n string) string { return "https://idp/authorize?state=" + s }
func (f *fakeProvider) Exchange(context.Context, string, string) (auth.Identity, error) {
	return auth.Identity{}, nil
}

func newCentralLogin(t *testing.T) (*CentralLogin, *SuperAdmins, *int) {
	t.Helper()
	d := openPlatform(t)
	kr, err := secrets.NewKeyring(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	admins := &SuperAdmins{DB: d}
	_ = admins.SyncFixed(context.Background(), []string{"ana@x.com"})
	built := 0
	cl := &CentralLogin{DB: d, Keyring: kr, Admins: admins, RedirectURL: "https://central.acme.com/central/auth/callback",
		Factory: func(_ context.Context, cfg config.OIDC, redirect string) (auth.IdentityProvider, error) {
			built++
			if cfg.ClientSecret != "segredo" || redirect == "" {
				return nil, errors.New("configuração inesperada")
			}
			return &fakeProvider{}, nil
		}}
	return cl, admins, &built
}

func TestCentralLoginConfigNeverReturnsTheSecretAndIsCached(t *testing.T) {
	cl, _, built := newCentralLogin(t)
	ctx := context.Background()
	if cl.Active(ctx) {
		t.Fatal("sem configuração não há provedor ativo")
	}
	if _, err := cl.Provider(ctx); !errors.Is(err, ErrNoCentralLogin) {
		t.Fatalf("sem provedor: %v", err)
	}
	if err := cl.SetConfig(ctx, CentralLoginConfig{Issuer: "https://idp.acme.com/", ClientID: "id"}); err == nil {
		t.Error("o primeiro cadastro exige o segredo")
	}
	if err := cl.SetConfig(ctx, CentralLoginConfig{Issuer: "https://idp.acme.com/", ClientID: "id", ClientSecret: "segredo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := cl.Config(ctx)
	if cfg.Issuer != "https://idp.acme.com" || cfg.ClientID != "id" || cfg.ClientSecret != "" || !cfg.HasSecret || !cfg.Enabled {
		t.Errorf("config = %+v", cfg)
	}
	var raw []byte
	_ = cl.DB.Read.QueryRow(`SELECT secret_enc FROM central_login`).Scan(&raw)
	if bytes.Contains(raw, []byte("segredo")) {
		t.Error("o segredo não pode ficar em claro")
	}
	if !cl.Active(ctx) {
		t.Fatal("deveria estar ativo")
	}
	for i := 0; i < 3; i++ {
		if _, err := cl.Provider(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if *built != 1 {
		t.Errorf("o provedor deveria ser montado uma vez só: %d", *built)
	}
	// trocar o emissor mantendo o segredo (campo vazio) remonta o provedor
	if err := cl.SetConfig(ctx, CentralLoginConfig{Issuer: "https://outro.acme.com", ClientID: "id", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Provider(ctx); err != nil || *built != 2 {
		t.Errorf("remontar: built=%d err=%v", *built, err)
	}
	// desligado, não é mais ativo
	_ = cl.SetConfig(ctx, CentralLoginConfig{Issuer: "https://outro.acme.com", ClientID: "id", Enabled: false})
	if cl.Active(ctx) {
		t.Error("desligado")
	}
}

func TestCentralSessionsBelongToSuperAdminsOnly(t *testing.T) {
	cl, admins, _ := newCentralLogin(t)
	ctx := context.Background()
	if _, _, err := cl.CreateSession(ctx, "intruso@x.com", ""); !errors.Is(err, ErrNoCentralSession) {
		t.Fatalf("quem não é super admin não abre sessão: %v", err)
	}
	cookie, exp, err := cl.CreateSession(ctx, "ANA@x.com", "navegador")
	if err != nil || !exp.After(time.Now()) {
		t.Fatal(err)
	}
	a, err := cl.Lookup(ctx, cookie)
	if err != nil || a.Email != "ana@x.com" || a.Source != SourceEnv {
		t.Fatalf("lookup = %+v %v", a, err)
	}
	if _, err := cl.Lookup(ctx, cookie+"x"); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("cookie adulterado: %v", err)
	}
	if _, err := cl.Lookup(ctx, "lixo"); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("cookie lixo: %v", err)
	}

	// quem deixa de ser super admin perde a sessão na hora
	_, _ = admins.Add(ctx, "ana@x.com", "bia@x.com", "")
	bc, _, _ := cl.CreateSession(ctx, "bia@x.com", "")
	if _, err := cl.Lookup(ctx, bc); err != nil {
		t.Fatal(err)
	}
	if err := admins.Remove(ctx, "ana@x.com", "bia@x.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Lookup(ctx, bc); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("sessão de quem saiu: %v", err)
	}

	// logout e expiração
	_ = cl.DeleteSession(ctx, cookie)
	if _, err := cl.Lookup(ctx, cookie); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("depois do logout: %v", err)
	}
	c2, _, _ := cl.CreateSession(ctx, "ana@x.com", "")
	cl.Now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	if _, err := cl.Lookup(ctx, c2); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("expirada: %v", err)
	}
	if err := cl.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCentralSessionCookieFromAnotherInstallationDoesNotValidate(t *testing.T) {
	a, _, _ := newCentralLogin(t)
	cookie, _, _ := a.CreateSession(context.Background(), "ana@x.com", "")
	b, _, _ := newCentralLogin(t)
	b.Keyring, _ = secrets.NewKeyring(bytes.Repeat([]byte{6}, 32))
	if _, err := b.Lookup(context.Background(), cookie); !errors.Is(err, ErrNoCentralSession) {
		t.Errorf("outra chave mestra: %v", err)
	}
}
