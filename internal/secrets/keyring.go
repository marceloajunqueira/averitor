package secrets

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"sync"

	"golang.org/x/crypto/hkdf"

	"github.com/averitor/averitor/internal/db"
)

const (
	tenantSalt   = "averitor/tenant/v1"
	platformInfo = "platform"
)

type scopeKey struct{}

// WithPlatform marca o contexto como de escopo de plataforma: o Sealer do Keyring usa a chave da plataforma.
func WithPlatform(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopeKey{}, true)
}

// Keyring deriva, da chave mestra, uma chave por tenant e uma da plataforma.
type Keyring struct {
	master []byte

	mu     sync.Mutex
	boxes  map[string]*Box
	legacy func(tenantID string) bool
}

// NewKeyring cria o Keyring; a chave mestra deve ter 32 bytes.
func NewKeyring(master []byte) (*Keyring, error) {
	if _, err := New(master); err != nil {
		return nil, err
	}
	return &Keyring{master: append([]byte(nil), master...), boxes: map[string]*Box{}}, nil
}

// SetLegacy define quais tenants ainda têm valores cifrados com a chave mestra pura (instalações anteriores à spec 004): para
// eles Open tenta também a chave mestra, e Seal já grava com a chave derivada.
func (k *Keyring) SetLegacy(f func(tenantID string) bool) {
	k.mu.Lock()
	k.legacy = f
	k.mu.Unlock()
}

func (k *Keyring) derive(info string) *Box {
	k.mu.Lock()
	defer k.mu.Unlock()
	if b, ok := k.boxes[info]; ok {
		return b
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, k.master, []byte(tenantSalt), []byte(info)), key); err != nil {
		panic(err) // HKDF-SHA256 entrega até 8160 bytes; 32 nunca falha
	}
	b, _ := New(key)
	k.boxes[info] = b
	return b
}

// TenantKey devolve a chave de 32 bytes do tenant (usada também para assinar as sessões); nunca a grave nem a registre.
func (k *Keyring) TenantKey(tenantID string) []byte { return k.deriveKey("tenant:" + tenantID) }

// PlatformKey devolve a chave de 32 bytes da plataforma.
func (k *Keyring) PlatformKey() []byte { return k.deriveKey(platformInfo) }

func (k *Keyring) deriveKey(info string) []byte {
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, k.master, []byte(tenantSalt), []byte(info)), key); err != nil {
		panic(err)
	}
	return key
}

// Tenant devolve o Sealer do tenant. Com legacy, valores antigos (cifrados com a chave mestra pura) ainda abrem.
func (k *Keyring) Tenant(tenantID string, legacy bool) Sealer {
	return &tenantBox{derived: k.derive("tenant:" + tenantID), master: k.masterBox(legacy)}
}

// Platform devolve o Sealer da plataforma.
func (k *Keyring) Platform() Sealer { return &tenantBox{derived: k.derive(platformInfo)} }

func (k *Keyring) masterBox(legacy bool) *Box {
	if !legacy {
		return nil
	}
	b, _ := New(k.master)
	return b
}

// Sealer devolve o Sealer que escolhe a chave pelo contexto: o tenant do contexto (db.WithTenant ou orgctx.With) ou, com
// WithPlatform, a plataforma. Sem nenhum dos dois, falha com ErrNoScope.
func (k *Keyring) Sealer() Sealer { return routedSealer{k: k} }

// SealerFor é o Sealer com um tenant padrão para as chamadas sem tenant no contexto (instalação standalone).
func (k *Keyring) SealerFor(defaultTenant string) Sealer {
	return routedSealer{k: k, def: defaultTenant}
}

// NeedsReseal diz se sealed só abre com a chave mestra pura, isto é, se vale regravá-lo com a chave do tenant.
func (k *Keyring) NeedsReseal(ctx context.Context, tenantID string, sealed []byte) bool {
	if _, err := k.derive("tenant:"+tenantID).Open(ctx, sealed); err == nil {
		return false
	}
	b := k.masterBox(true)
	_, err := b.Open(ctx, sealed)
	return err == nil
}

type tenantBox struct {
	derived *Box
	master  *Box // só para tenants com valores antigos
}

func (t *tenantBox) Seal(ctx context.Context, plain []byte) ([]byte, error) {
	return t.derived.Seal(ctx, plain)
}

func (t *tenantBox) Open(ctx context.Context, sealed []byte) ([]byte, error) {
	plain, err := t.derived.Open(ctx, sealed)
	if err == nil || t.master == nil || !errors.Is(err, ErrForeignKey) {
		return plain, err
	}
	return t.master.Open(ctx, sealed)
}

type routedSealer struct {
	k   *Keyring
	def string
}

func (r routedSealer) pick(ctx context.Context) (Sealer, error) {
	if ctx.Value(scopeKey{}) != nil {
		return r.k.Platform(), nil
	}
	id, ok := db.TenantFrom(ctx)
	if !ok {
		id = r.def
	}
	if id == "" {
		return nil, ErrNoScope
	}
	r.k.mu.Lock()
	f := r.k.legacy
	r.k.mu.Unlock()
	return r.k.Tenant(id, f != nil && f(id)), nil
}

func (r routedSealer) Seal(ctx context.Context, plain []byte) ([]byte, error) {
	s, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return s.Seal(ctx, plain)
}

func (r routedSealer) Open(ctx context.Context, sealed []byte) ([]byte, error) {
	s, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return s.Open(ctx, sealed)
}
