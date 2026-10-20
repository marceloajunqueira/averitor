package auth

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

func TestSessionSignedForOneTenantIsInvalidInAnother(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	u, err := users.New(d).Create(context.Background(), org, "maria@acme.com", "Maria", users.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	kr, _ := secrets.NewKeyring(bytes.Repeat([]byte{4}, 32))
	s := NewSessions(d, bytes.Repeat([]byte{4}, 32), time.Hour).WithKeyFunc(func(ctx context.Context) []byte {
		id, _ := db.TenantFrom(ctx)
		return TenantSessionKey(kr.TenantKey(id))
	})
	ctxA := db.WithTenant(context.Background(), "tenant-a")
	cookie, _, err := s.Create(ctxA, u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Lookup(ctxA, cookie); err != nil || got != u.ID {
		t.Fatalf("no próprio tenant: %q %v", got, err)
	}
	if _, err := s.Lookup(db.WithTenant(context.Background(), "tenant-b"), cookie); !errors.Is(err, ErrNoSession) {
		t.Errorf("o cookie de um tenant não pode valer em outro: %v", err)
	}
}

func TestLegacyTenantKeepsSessionsOpenedBeforeTheUpgrade(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	u, err := users.New(d).Create(context.Background(), org, "ana@acme.com", "Ana", users.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	master := bytes.Repeat([]byte{5}, 32)
	before := NewSessions(d, master, time.Hour) // como a instalação anterior assinava
	cookie, _, err := before.Create(context.Background(), u.ID, "")
	if err != nil {
		t.Fatal(err)
	}

	after := NewSessions(d, master, time.Hour).WithKeyFunc(func(ctx context.Context) []byte {
		if id, _ := db.TenantFrom(ctx); id == "legacy" {
			return LegacySessionKey(master)
		}
		return TenantSessionKey(bytes.Repeat([]byte{1}, 32))
	})
	if got, err := after.Lookup(db.WithTenant(context.Background(), "legacy"), cookie); err != nil || got != u.ID {
		t.Fatalf("a sessão antiga deveria continuar valendo no tenant legado: %q %v", got, err)
	}
	if _, err := after.Lookup(db.WithTenant(context.Background(), "novo"), cookie); !errors.Is(err, ErrNoSession) {
		t.Errorf("a sessão antiga não vale em outro tenant: %v", err)
	}
}
