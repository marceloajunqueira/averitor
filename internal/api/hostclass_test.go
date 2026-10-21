package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
)

func TestHostDispatchByClass(t *testing.T) {
	d, err := platformdb.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1','acme','Acme','active','2026-01-01'), ('t2','velha','Velha','removed','2026-01-01')`,
		`INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES ('acme.exemplo.com','t1','primary','x'), ('antigo.exemplo.com','t1','alias','x'), ('velha.exemplo.com','t2','primary','x')`,
	} {
		if _, err := d.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	idx := platform.NewHostIndex(d, "central.exemplo.com")
	if err := idx.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	mark := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	h := HostDispatch{Index: idx, Central: mark("central"), Tenant: mark("tenant")}
	get := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr
	}

	if rr := get("central.exemplo.com:8080", "/x"); rr.Body.String() != "central" {
		t.Errorf("central = %q", rr.Body)
	}
	if rr := get("ACME.exemplo.com", "/x"); rr.Body.String() != "tenant" {
		t.Errorf("tenant = %q", rr.Body)
	}
	rr := get("antigo.exemplo.com", "/a/b?c=1")
	if rr.Code != http.StatusPermanentRedirect || rr.Header().Get("Location") != "http://acme.exemplo.com/a/b?c=1" {
		t.Errorf("alias = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	// webhook (POST) no alias não é redirecionado: vai ao tenant
	rp := httptest.NewRequest("POST", "/hooks/x", strings.NewReader("{}"))
	rp.Host = "antigo.exemplo.com"
	rrp := httptest.NewRecorder()
	h.ServeHTTP(rrp, rp)
	if rrp.Code != 200 || rrp.Body.String() != "tenant" {
		t.Errorf("POST no alias = %d %q", rrp.Code, rrp.Body)
	}
	for _, host := range []string{"desconhecido.exemplo.com", "velha.exemplo.com", "127.0.0.1:8080"} {
		rr := get(host, "/api/v1/me")
		if rr.Code != 404 || strings.Contains(rr.Body.String(), "Acme") || strings.Contains(rr.Body.String(), "central") {
			t.Errorf("%s = %d %q", host, rr.Code, rr.Body)
		}
	}
	// atrás de um túnel o Averitor recebe HTTP puro: o esquema configurado vale para o redirecionamento do endereço antigo
	h.Scheme = "https"
	if rr := get("antigo.exemplo.com", "/a"); rr.Header().Get("Location") != "https://acme.exemplo.com/a" {
		t.Errorf("alias com esquema configurado = %q", rr.Header().Get("Location"))
	}
	h.Scheme = ""
	// o gateway fala com o Averitor pelo endereço interno: as rotas dele vão à central em qualquer host
	if rr := get("averitor:8080", "/internal/gateway/snapshot"); rr.Body.String() != "central" {
		t.Errorf("rota do gateway por host interno = %d %q", rr.Code, rr.Body)
	}
	// a saúde do contêiner responde em qualquer host
	if rr := get("127.0.0.1:8080", "/healthz"); rr.Code != 200 || rr.Body.String() != "ok" {
		t.Errorf("healthz = %d %q", rr.Code, rr.Body)
	}
}
