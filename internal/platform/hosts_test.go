package platform

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
)

func seedTenant(t testing.TB, d *db.DB, id, slug, state string, hosts ...[3]string) {
	t.Helper()
	if _, err := d.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, ?, ?, ?, ?)`, id, slug, "Empresa "+slug, state, db.Now()); err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts { // {host, kind, expires_at}
		var exp any
		if h[2] != "" {
			exp = h[2]
		}
		if _, err := d.Write.Exec(`INSERT INTO tenant_hosts (host, tenant_id, kind, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`, h[0], id, h[1], exp, db.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"Acme.Central.Example.com:8080": "acme.central.example.com",
		"acme.example.com.":             "acme.example.com",
		"  LOCALHOST ":                  "localhost",
		"[::1]:8080":                    "::1",
	} {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q) = %q, esperava %q", in, got, want)
		}
	}
}

func TestClassifyCentralTenantAndUnknownHosts(t *testing.T) {
	d := openPlatform(t)
	seedTenant(t, d, "t-acme", "acme", "active", [3]string{"acme.central.example.com", "primary", ""})
	idx := NewHostIndex(d, "central.example.com")
	if err := idx.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c, _ := idx.Classify("Central.Example.com:443"); c != ClassCentral {
		t.Errorf("central = %v", c)
	}
	c, ref := idx.Classify("acme.central.example.com:8080")
	if c != ClassTenant || ref.ID != "t-acme" || ref.Slug != "acme" || ref.State != "active" || ref.Primary != "acme.central.example.com" {
		t.Errorf("tenant = %v %+v", c, ref)
	}
	if c, _ := idx.Classify("zzz.central.example.com"); c != ClassUnknown {
		t.Errorf("desconhecido = %v", c)
	}
}

func TestAliasExpiresAndPointsToThePrimaryHost(t *testing.T) {
	d := openPlatform(t)
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	seedTenant(t, d, "t1", "novo", "active",
		[3]string{"novo.example.com", "primary", ""}, [3]string{"antigo.example.com", "alias", soon})
	idx := NewHostIndex(d, "")
	_ = idx.Reload(context.Background())
	c, ref := idx.Classify("antigo.example.com")
	if c != ClassTenant || !ref.Alias || ref.Primary != "novo.example.com" {
		t.Fatalf("alias vigente = %v %+v", c, ref)
	}
	idx.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if c, _ := idx.Classify("antigo.example.com"); c != ClassUnknown {
		t.Errorf("alias vencido deveria ser desconhecido: %v", c)
	}
	if c, _ := idx.Classify("novo.example.com"); c != ClassTenant {
		t.Errorf("o principal continua valendo: %v", c)
	}
}

func TestHostResolverByRequestHost(t *testing.T) {
	d := openPlatform(t)
	seedTenant(t, d, "t-on", "ativo", "active", [3]string{"ativo.example.com", "primary", ""})
	seedTenant(t, d, "t-susp", "susp", "suspended", [3]string{"susp.example.com", "primary", ""})
	seedTenant(t, d, "t-rem", "rem", "removed", [3]string{"rem.example.com", "primary", ""})
	idx := NewHostIndex(d, "central.example.com")
	_ = idx.Reload(context.Background())
	res := HostResolver{Index: idx}
	get := func(host string) (string, error) {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = host
		return res.Resolve(r)
	}
	if id, err := get("ativo.example.com"); err != nil || id != "t-on" {
		t.Errorf("ativo = %q, %v", id, err)
	}
	if id, err := get("susp.example.com"); err != nil || id != "t-susp" {
		t.Errorf("suspenso resolve para mostrar \"Ambiente suspenso\": %q, %v", id, err)
	}
	if _, err := get("rem.example.com"); !errors.Is(err, ErrTenantRemoved) {
		t.Errorf("removido: %v", err)
	}
	if _, err := get("central.example.com"); !errors.Is(err, ErrCentralHost) {
		t.Errorf("central: %v", err)
	}
	if _, err := get("nada.example.com"); !errors.Is(err, ErrUnknownHost) {
		t.Errorf("desconhecido: %v", err)
	}
}

func TestReloadPicksUpNewTenants(t *testing.T) {
	d := openPlatform(t)
	idx := NewHostIndex(d, "")
	_ = idx.Reload(context.Background())
	if c, _ := idx.Classify("a.example.com"); c != ClassUnknown {
		t.Fatal("ainda não existe")
	}
	seedTenant(t, d, "t1", "aaa", "active", [3]string{"a.example.com", "primary", ""})
	_ = idx.Reload(context.Background())
	if c, _ := idx.Classify("a.example.com"); c != ClassTenant {
		t.Error("deveria existir depois do Reload")
	}
}
