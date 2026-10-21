package memory

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

type multiServer struct {
	addr string
	key  []byte
	dir  string
	logs *bytes.Buffer
}

// bootMulti sobe o binário de verdade numa instalação nova em modo multi-tenant (central em central.acme.test, tenants em
// <slug>.acme.test); os hosts são escolhidos pelo cabeçalho Host, e o Docker é imitado.
func bootMulti(t *testing.T, bin string) *multiServer {
	t.Helper()
	dir := t.TempDir()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	addr := freePort(t)
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+addr, "PUBLIC_URL=http://central.acme.test:"+strings.Split(addr, ":")[1], "TENANT_DOMAIN=acme.test",
		"AVERITOR_MODE=multi-tenant", "DATA_DIR="+dir, "SECRET_KEY="+base64.StdEncoding.EncodeToString(key),
		"BOOTSTRAP_ADMIN_EMAIL=root@acme.test", "BOOTSTRAP_TOKEN=token-de-primeiro-acesso-123",
		"DOCKER_HOST=unix://"+fakeDocker(t), "GOMEMLIMIT=",
	)
	logs := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("o servidor não subiu: %v\n%s", err, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &multiServer{addr: addr, key: key, dir: dir, logs: logs}
}

func (m *multiServer) host(sub string) string {
	port := strings.Split(m.addr, ":")[1]
	return sub + ".acme.test:" + port
}

func (m *multiServer) do(t *testing.T, method, host, path, body string, cookies ...*http.Cookie) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+m.addr+path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Origin", "http://"+host)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// tenantCookie abre uma sessão de admin direto no banco do tenant, assinada com a chave dele.
func (m *multiServer) tenantCookie(t *testing.T, tenantID, email string) *http.Cookie {
	t.Helper()
	ctx := orgctx.With(context.Background(), tenantID)
	pool := db.NewPool(m.dir, db.PoolOptions{MaxOpen: 2})
	defer pool.Close()
	d := pool.DB()
	u, err := users.New(d).GetByEmail(ctx, tenantID, email)
	if err != nil {
		t.Fatalf("admin %s do tenant: %v", email, err)
	}
	kr, _ := secrets.NewKeyring(m.key)
	sessions := auth.NewSessions(d, m.key, time.Hour).WithKeyFunc(func(context.Context) []byte { return auth.TenantSessionKey(kr.TenantKey(tenantID)) })
	value, _, err := sessions.Create(ctx, u.ID, "teste")
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: auth.CookieName, Value: value}
}

// O servidor real em multi-tenant: a central cria tenants, cada subdomínio enxerga só o seu, a sessão de um não vale no outro nem
// na central, host desconhecido recebe a página neutra, a suspensão de um não toca o outro e as tarefas rodam por tenant.
func TestMultiTenantServerIsolatesTenantsAndRunsPerTenantJobs(t *testing.T) {
	if testing.Short() {
		t.Skip("sobe o servidor de verdade")
	}
	bin := buildServer(t)
	m := bootMulti(t, bin)
	central := m.host("central")

	if code, _, _ := m.do(t, "GET", central, "/api/v1/central/me", ""); code != 401 {
		t.Fatalf("a central sem sessão = %d", code)
	}
	// o setup é por host: pelo cabeçalho da central ele abre a sessão da central
	req, _ := http.NewRequest("POST", "http://"+m.addr+"/central/auth/setup", strings.NewReader(`{"token":"token-de-primeiro-acesso-123"}`))
	req.Host = central
	req.Header.Set("Origin", "http://"+central)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("setup da central = %v %v\n%s", resp, err, m.logs.String())
	}
	resp.Body.Close()
	var root *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "averitor_central" {
			root = c
		}
	}
	if root == nil {
		t.Fatal("o setup não abriu a sessão da central")
	}

	create := func(slug, admin string) string {
		code, body, _ := m.do(t, "POST", central, "/api/v1/central/tenants", `{"name":"`+slug+`","slug":"`+slug+`","adminEmails":["`+admin+`"]}`, root)
		if code != 201 {
			t.Fatalf("criar %s = %d %s\n%s", slug, code, body, m.logs.String())
		}
		var out struct{ Tenant struct{ ID string } }
		_ = json.Unmarshal([]byte(body), &out)
		return out.Tenant.ID
	}
	idA, idB := create("alfa", "dono@alfa.test"), create("beta", "dono@beta.test")
	cookieA, cookieB := m.tenantCookie(t, idA, "dono@alfa.test"), m.tenantCookie(t, idB, "dono@beta.test")

	// cada subdomínio responde pelo seu tenant
	for _, c := range []struct {
		sub    string
		cookie *http.Cookie
		email  string
	}{{"alfa", cookieA, "dono@alfa.test"}, {"beta", cookieB, "dono@beta.test"}} {
		code, body, _ := m.do(t, "GET", m.host(c.sub), "/api/v1/me", "", c.cookie)
		if code != 200 || !strings.Contains(body, c.email) {
			t.Fatalf("%s /me = %d %s", c.sub, code, body)
		}
	}
	// a sessão de um tenant não vale no outro, nem na central
	if code, _, _ := m.do(t, "GET", m.host("beta"), "/api/v1/me", "", cookieA); code != 401 {
		t.Errorf("sessão do alfa no beta = %d", code)
	}
	if code, _, _ := m.do(t, "GET", central, "/api/v1/central/me", "", &http.Cookie{Name: "averitor_central", Value: cookieA.Value}); code != 401 {
		t.Errorf("sessão do alfa na central = %d", code)
	}
	// a central não serve o portal do tenant e o tenant não serve a central
	if code, _, _ := m.do(t, "GET", m.host("alfa"), "/api/v1/central/tenants", "", cookieA); code == 200 {
		t.Errorf("o portal do tenant serviu a API da central: %d", code)
	}
	if code, _, _ := m.do(t, "GET", central, "/api/v1/me", "", cookieA); code != 404 && code != 401 {
		t.Errorf("a central serviu a API do tenant: %d", code)
	}
	// host desconhecido: página neutra, a mesma para qualquer um
	code1, body1, _ := m.do(t, "GET", m.host("inexistente"), "/", "")
	code2, body2, _ := m.do(t, "GET", "outro.dominio.test", "/", "")
	if code1 != 404 || code2 != 404 || body1 != body2 || strings.Contains(strings.ToLower(body1), "alfa") {
		t.Errorf("host desconhecido = %d/%d, corpos iguais=%v", code1, code2, body1 == body2)
	}

	// suspender o alfa bloqueia o alfa e não toca o beta
	if code, body, _ := m.do(t, "POST", central, "/api/v1/central/tenants/"+idA+"/suspend", `{"reason":"teste de suspensão"}`, root); code != 200 && code != 202 && code != 204 {
		t.Fatalf("suspender = %d %s", code, body)
	}
	if code, body, _ := m.do(t, "GET", m.host("alfa"), "/api/v1/apps", "", cookieA); code != 403 || !strings.Contains(body, "tenant.suspended") {
		t.Errorf("tenant suspenso = %d %s", code, body)
	}
	if code, _, _ := m.do(t, "GET", m.host("beta"), "/api/v1/apps", "", cookieB); code != 200 {
		t.Errorf("o beta deveria seguir normal: %d", code)
	}

	// as tarefas por tenant rodam e ficam registradas na plataforma (o alfa suspenso não conta)
	deadline := time.Now().Add(40 * time.Second)
	for {
		plat, err := platformdb.Open(context.Background(), m.dir)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		_ = plat.Read.QueryRow(`SELECT COUNT(DISTINCT job) FROM job_runs WHERE tenant_id = ? AND last_error = ''`, idB).Scan(&n)
		_ = plat.Close()
		if n >= 5 {
			break
		}
		if time.Now().After(deadline) {
			plat, _ := platformdb.Open(context.Background(), m.dir)
			rows, _ := plat.Read.Query(`SELECT tenant_id, job, last_error FROM job_runs`)
			var dump []string
			for rows != nil && rows.Next() {
				var a, b, c string
				_ = rows.Scan(&a, &b, &c)
				dump = append(dump, a[:6]+" "+b+" "+c)
			}
			t.Fatalf("o beta só teve %d tarefas executadas; registros: %v\n%s", n, dump, m.logs.String())
		}
		time.Sleep(500 * time.Millisecond)
	}
	if strings.Contains(m.logs.String(), "falhou") && strings.Contains(m.logs.String(), `"level":"ERROR"`) {
		t.Logf("erros no log:\n%s", m.logs.String())
	}
}
