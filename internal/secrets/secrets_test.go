package secrets

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db"
)

var master = bytes.Repeat([]byte{7}, 32)

func TestSealOpenRoundTrip(t *testing.T) {
	s, err := New(master)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sealed, err := s.Seal(ctx, []byte("sk-segredo"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("sk-segredo")) {
		t.Fatal("o texto claro não pode aparecer no valor cifrado")
	}
	plain, err := s.Open(ctx, sealed)
	if err != nil || string(plain) != "sk-segredo" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	s, _ := New(bytes.Repeat([]byte{1}, 32))
	a, _ := s.Seal(context.Background(), []byte("x"))
	b, _ := s.Seal(context.Background(), []byte("x"))
	if bytes.Equal(a, b) {
		t.Fatal("dois Seal do mesmo valor devem diferir")
	}
}

func TestOpenRejectsTamperedAndForeignValues(t *testing.T) {
	ctx := context.Background()
	s, _ := New(bytes.Repeat([]byte{1}, 32))
	other, _ := New(bytes.Repeat([]byte{2}, 32))
	sealed, _ := s.Seal(ctx, []byte("valor"))
	sealed[len(sealed)-1] ^= 0xff
	if _, err := s.Open(ctx, sealed); err == nil {
		t.Fatal("valor adulterado não pode abrir")
	}
	good, _ := s.Seal(ctx, []byte("valor"))
	if _, err := other.Open(ctx, good); !errors.Is(err, ErrForeignKey) {
		t.Fatalf("outra chave: %v", err)
	}
	if _, err := s.Open(ctx, []byte("curto")); err == nil {
		t.Fatal("valor curto não pode abrir")
	}
	if _, err := New([]byte("curta")); err == nil {
		t.Fatal("chave de tamanho errado deveria ser recusada")
	}
}

func TestKeyringDerivesDifferentKeysPerTenant(t *testing.T) {
	kr, err := NewKeyring(master)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, b := kr.Tenant("tenant-a", false), kr.Tenant("tenant-b", false)
	sealed, _ := a.Seal(ctx, []byte("segredo-a"))
	if plain, err := a.Open(ctx, sealed); err != nil || string(plain) != "segredo-a" {
		t.Fatalf("o próprio tenant abre: %q %v", plain, err)
	}
	if _, err := b.Open(ctx, sealed); !errors.Is(err, ErrForeignKey) {
		t.Errorf("outro tenant não abre: %v", err)
	}
	if _, err := kr.Platform().Open(ctx, sealed); !errors.Is(err, ErrForeignKey) {
		t.Errorf("a plataforma não abre segredo de tenant: %v", err)
	}
	if bytes.Equal(kr.TenantKey("tenant-a"), kr.TenantKey("tenant-b")) || bytes.Equal(kr.TenantKey("tenant-a"), kr.PlatformKey()) {
		t.Error("as chaves derivadas precisam ser diferentes")
	}
	if bytes.Equal(kr.TenantKey("tenant-a"), master) {
		t.Error("a chave derivada não pode ser a chave mestra")
	}
	other, _ := NewKeyring(bytes.Repeat([]byte{8}, 32))
	if _, err := other.Tenant("tenant-a", false).Open(ctx, sealed); !errors.Is(err, ErrForeignKey) {
		t.Errorf("outra instalação (outra chave mestra) não abre: %v", err)
	}
}

func TestLegacyTenantOpensValuesSealedWithTheMasterKey(t *testing.T) {
	ctx := context.Background()
	kr, _ := NewKeyring(master)
	pure, _ := New(master)
	old, _ := pure.Seal(ctx, []byte("valor-antigo"))

	if _, err := kr.Tenant("t1", false).Open(ctx, old); !errors.Is(err, ErrForeignKey) {
		t.Fatalf("tenant sem legado não deveria abrir: %v", err)
	}
	legacy := kr.Tenant("t1", true)
	if plain, err := legacy.Open(ctx, old); err != nil || string(plain) != "valor-antigo" {
		t.Fatalf("tenant legado abre o valor antigo: %q %v", plain, err)
	}
	fresh, _ := legacy.Seal(ctx, []byte("novo"))
	if _, err := pure.Open(ctx, fresh); !errors.Is(err, ErrForeignKey) {
		t.Error("o valor novo não pode ser cifrado com a chave mestra pura")
	}
	if !kr.NeedsReseal(ctx, "t1", old) || kr.NeedsReseal(ctx, "t1", fresh) {
		t.Error("NeedsReseal deve ser verdadeiro só para o valor antigo")
	}
}

func TestRoutedSealerUsesTheTenantOfTheContext(t *testing.T) {
	kr, _ := NewKeyring(master)
	kr.SetLegacy(func(id string) bool { return id == "legado" })
	s := kr.Sealer()
	bg := context.Background()
	if _, err := s.Seal(bg, []byte("x")); !errors.Is(err, ErrNoScope) {
		t.Fatalf("sem tenant: %v", err)
	}
	ctxA := db.WithTenant(bg, "a")
	sealed, err := s.Seal(ctxA, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(db.WithTenant(bg, "b"), sealed); !errors.Is(err, ErrForeignKey) {
		t.Errorf("tenant b abriu segredo do a: %v", err)
	}
	if plain, err := s.Open(ctxA, sealed); err != nil || string(plain) != "x" {
		t.Errorf("tenant a: %q %v", plain, err)
	}
	pctx := WithPlatform(bg)
	ps, err := s.Seal(pctx, []byte("p"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctxA, ps); !errors.Is(err, ErrForeignKey) {
		t.Errorf("tenant abriu segredo da plataforma: %v", err)
	}
	pure, _ := New(master)
	old, _ := pure.Seal(bg, []byte("antigo"))
	if plain, err := s.Open(db.WithTenant(bg, "legado"), old); err != nil || string(plain) != "antigo" {
		t.Errorf("tenant legado: %q %v", plain, err)
	}
}
