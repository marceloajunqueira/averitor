package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platformdb"
)

func openPlatform(t testing.TB) *db.DB {
	t.Helper()
	d, err := platformdb.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestResolveModeDefaultsToStandaloneAndPersists(t *testing.T) {
	d := openPlatform(t)
	ctx := context.Background()
	m, err := ResolveMode(ctx, d, "")
	if err != nil || m != Standalone {
		t.Fatalf("primeira subida sem pedido = %q, %v", m, err)
	}
	if m, err := ResolveMode(ctx, d, ""); err != nil || m != Standalone {
		t.Errorf("segunda subida = %q, %v", m, err)
	}
	if m, err := ResolveMode(ctx, d, "standalone"); err != nil || m != Standalone {
		t.Errorf("pedido igual ao gravado = %q, %v", m, err)
	}
}

func TestResolveModeRefusesToStartWhenTheRequestContradictsTheStoredMode(t *testing.T) {
	d := openPlatform(t)
	ctx := context.Background()
	if m, err := ResolveMode(ctx, d, "multi-tenant"); err != nil || m != MultiTenant {
		t.Fatalf("primeira subida pedindo multi-tenant = %q, %v", m, err)
	}
	if _, err := ResolveMode(ctx, d, "standalone"); !errors.Is(err, ErrModeConflict) {
		t.Fatalf("pedir standalone numa instalação multi-tenant deveria recusar: %v", err)
	}
	if m, err := ResolveMode(ctx, d, ""); err != nil || m != MultiTenant {
		t.Errorf("sem pedido vale o gravado: %q, %v", m, err)
	}

	d2 := openPlatform(t)
	_, _ = ResolveMode(ctx, d2, "")
	if _, err := ResolveMode(ctx, d2, "multi-tenant"); !errors.Is(err, ErrModeConflict) {
		t.Errorf("standalone → multi-tenant só pela conversão guiada: %v", err)
	}
}

func TestResolveModeRejectsUnknownFirstRequest(t *testing.T) {
	if _, err := ResolveMode(context.Background(), openPlatform(t), "cluster"); err == nil {
		t.Fatal("modo desconhecido deveria falhar")
	}
}

func TestSetModeIsUsedByTheConversion(t *testing.T) {
	d := openPlatform(t)
	ctx := context.Background()
	_, _ = ResolveMode(ctx, d, "")
	if err := SetMode(ctx, d, MultiTenant); err != nil {
		t.Fatal(err)
	}
	if m, _ := ResolveMode(ctx, d, ""); m != MultiTenant {
		t.Errorf("modo = %q", m)
	}
}
