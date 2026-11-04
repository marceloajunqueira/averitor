package pubbackup

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/settings"
)

type fakeSource struct {
	def     int64
	contact string
	tenant  *int64
}

func (f fakeSource) Defaults(context.Context, string) (int64, string, error) {
	return f.def, f.contact, nil
}
func (f fakeSource) TenantLimit(context.Context, string) (*int64, error) { return f.tenant, nil }

func TestEffectiveLimitPrecedenceAppThenTenantThenDefault(t *testing.T) {
	ctx := context.Background()
	r, seed := newRepo(t)
	gb := func(n int64) *int64 { v := n << 30; return &v }

	l := &Limiter{Repo: r, Source: fakeSource{def: 5 << 30, contact: "ti@x.com"}}
	got, err := l.For(ctx, seed.Org, seed.App)
	if err != nil || got.Bytes != 5<<30 || got.Source != LimitFromDefault || got.Contact != "ti@x.com" {
		t.Fatalf("padrão = %+v %v", got, err)
	}
	l.Source = fakeSource{def: 5 << 30, tenant: gb(8)}
	if got, _ = l.For(ctx, seed.Org, seed.App); got.Bytes != 8<<30 || got.Source != LimitFromTenant {
		t.Fatalf("tenant = %+v", got)
	}
	if err := r.SetLimit(ctx, seed.App, gb(20)); err != nil {
		t.Fatal(err)
	}
	if got, _ = l.For(ctx, seed.Org, seed.App); got.Bytes != 20<<30 || got.Source != LimitFromApp {
		t.Fatalf("app = %+v", got)
	}
	_ = r.SetLimit(ctx, seed.App, nil)
	if got, _ = l.For(ctx, seed.Org, seed.App); got.Source != LimitFromTenant {
		t.Fatalf("sem exceção do app volta ao tenant: %+v", got)
	}
	// padrão inválido (zero) cai no de 5 GB
	l.Source = fakeSource{}
	if got, _ = l.For(ctx, seed.Org, seed.App); got.Bytes != 5<<30 {
		t.Fatalf("padrão zero = %+v", got)
	}
}

func TestBand(t *testing.T) {
	const lim = int64(1000)
	cases := []struct {
		used, limit int64
		want        int
	}{{0, lim, 0}, {799, lim, 0}, {800, lim, 80}, {999, lim, 80}, {1000, lim, 100}, {5000, lim, 100}, {10, 0, 0}, {-1, lim, 0}, {10, -5, 0}}
	for _, c := range cases {
		if got := Band(c.used, c.limit); got != c.want {
			t.Errorf("Band(%d,%d) = %d, esperado %d", c.used, c.limit, got, c.want)
		}
	}
	// sem estouro com valores grandes (2 TB)
	if got := Band(2<<40, 2<<40); got != 100 {
		t.Errorf("2 TB = %d", got)
	}
}

func TestStandaloneLimitsReadTheInstallationSettings(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	src := StandaloneLimits{Settings: set}
	if def, c, err := src.Defaults(ctx, org); err != nil || def != 5<<30 || c != "" {
		t.Fatalf("padrão = %d %q %v", def, c, err)
	}
	if _, err := set.SaveVolumeLimits(ctx, org, settings.VolumeLimits{DefaultBytes: 12 << 30, Contact: "ti"}); err != nil {
		t.Fatal(err)
	}
	if def, c, _ := src.Defaults(ctx, org); def != 12<<30 || c != "ti" {
		t.Fatalf("configurado = %d %q", def, c)
	}
	if tl, err := src.TenantLimit(ctx, org); err != nil || tl != nil {
		t.Fatalf("standalone não tem exceção por tenant: %v %v", tl, err)
	}
}

func TestPlatformLimitsDefaultsTenantExceptionAndValidation(t *testing.T) {
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	if _, err := plat.Write.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1', 'acme', 'Acme', 'active', 'x')`); err != nil {
		t.Fatal(err)
	}
	p := PlatformLimits{DB: plat}
	if def, c, err := p.Defaults(ctx, "t1"); err != nil || def != 5<<30 || c != "" {
		t.Fatalf("padrão = %d %q %v", def, c, err)
	}
	if err := p.SaveDefaults(ctx, 20<<30, "falar com a central"); err != nil {
		t.Fatal(err)
	}
	if def, c, _ := p.Defaults(ctx, "t1"); def != 20<<30 || c != "falar com a central" {
		t.Fatalf("configurado = %d %q", def, c)
	}
	if err := p.SaveDefaults(ctx, 10<<20, ""); err == nil {
		t.Fatal("abaixo de 100 MB deveria ser recusado")
	}
	if tl, err := p.TenantLimit(ctx, "t1"); err != nil || tl != nil {
		t.Fatalf("sem exceção = %v %v", tl, err)
	}
	v := int64(50 << 30)
	if err := p.SetTenantLimit(ctx, "t1", &v); err != nil {
		t.Fatal(err)
	}
	if tl, _ := p.TenantLimit(ctx, "t1"); tl == nil || *tl != v {
		t.Fatalf("exceção = %v", tl)
	}
	bad := int64(3 << 40)
	if err := p.SetTenantLimit(ctx, "t1", &bad); err == nil {
		t.Fatal("acima de 2 TB deveria ser recusado")
	}
	if err := p.SetTenantLimit(ctx, "nao-existe", &v); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("tenant inexistente = %v", err)
	}
	if err := p.SetTenantLimit(ctx, "t1", nil); err != nil {
		t.Fatal(err)
	}
	if tl, _ := p.TenantLimit(ctx, "t1"); tl != nil {
		t.Fatal("a exceção deveria ter sido removida")
	}
	if tl, err := p.TenantLimit(ctx, "outro"); err != nil || tl != nil {
		t.Fatalf("tenant desconhecido = %v %v", tl, err)
	}
}
