package tenantlimits

import (
	"context"
	"sync"

	"github.com/averitor/averitor/internal/api/apierr"
)

// MovingError recusa a criação de app enquanto o tenant está em manutenção por uma movimentação de servidor.
type MovingError struct{}

func (*MovingError) Error() string { return "o tenant está em manutenção" }

// APIError diz à pessoa que o tenant está em manutenção, sem nomes de servidor.
func (*MovingError) APIError() *apierr.Error { return apierr.Conflict("tenant.moving", nil) }

// Guard admite a criação de apps pela cota do tenant. O bloqueio por tenant cobre da contagem à gravação do app, para que pedidos
// simultâneos nunca passem do limite de apps criados.
type Guard struct {
	Store *Store
	// CountApps conta os apps do tenant ao vivo (não o instantâneo de uso, que atrasa até 30 s).
	CountApps func(ctx context.Context, tenantID string) (int, error)
	// Moving diz se o tenant está em manutenção (movimentação de servidor).
	Moving func(ctx context.Context, tenantID string) bool

	locks sync.Map // tenantID → *sync.Mutex
}

func (g *Guard) lock(tenantID string) *sync.Mutex {
	m, _ := g.locks.LoadOrStore(tenantID, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// AdmitCreate confere se o tenant pode criar mais um app. Devolve release, que o chamador executa depois de gravar (ou desistir de
// gravar) o app; sem limite definido não há bloqueio nem consulta além da manutenção.
func (g *Guard) AdmitCreate(ctx context.Context, tenantID string) (func(), error) {
	noop := func() {}
	if g.Moving != nil && g.Moving(ctx, tenantID) {
		return noop, &MovingError{}
	}
	l, err := g.Store.Get(ctx, tenantID)
	if err != nil {
		return noop, err
	}
	if l.Empty() {
		return noop, nil
	}
	mu := g.lock(tenantID)
	mu.Lock()
	var once sync.Once
	release := func() { once.Do(mu.Unlock) }
	_, u, err := LoadTx(ctx, g.Store.DB.Read, tenantID, "")
	if err != nil {
		release()
		return noop, err
	}
	if g.CountApps != nil {
		n, err := g.CountApps(ctx, tenantID)
		if err != nil {
			release()
			return noop, err
		}
		u.Created = int64(n)
	}
	if lerr := Admit(l, u, Request{Kind: Create}); lerr != nil {
		release()
		return noop, lerr
	}
	return release, nil
}
