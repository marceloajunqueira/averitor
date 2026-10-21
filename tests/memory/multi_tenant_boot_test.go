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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/legacyfixture"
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

	var inviteLink string
	create := func(slug, admin string) string {
		code, body, _ := m.do(t, "POST", central, "/api/v1/central/tenants", `{"name":"`+slug+`","slug":"`+slug+`","adminEmails":["`+admin+`"]}`, root)
		if code != 201 {
			t.Fatalf("criar %s = %d %s\n%s", slug, code, body, m.logs.String())
		}
		var out struct {
			Tenant  struct{ ID string }
			Invites []struct{ Link string }
		}
		_ = json.Unmarshal([]byte(body), &out)
		if slug == "alfa" && len(out.Invites) > 0 {
			inviteLink = out.Invites[0].Link
		}
		return out.Tenant.ID
	}
	idA, idB := create("alfa", "dono@alfa.test"), create("beta", "dono@beta.test")

	// o convite do admin vale só no subdomínio do tenant dele e só uma vez
	if !strings.HasPrefix(inviteLink, "http://alfa.acme.test/auth/invite?token=") {
		t.Fatalf("link do convite = %q", inviteLink)
	}
	path := strings.TrimPrefix(inviteLink, "http://alfa.acme.test")
	if code, _, h := m.do(t, "GET", m.host("beta"), path, ""); code != 302 || !strings.Contains(h.Get("Location"), "login_error") {
		t.Errorf("convite do alfa no beta = %d %q", code, h.Get("Location"))
	}
	code, _, h := m.do(t, "GET", m.host("alfa"), path, "")
	if code != 302 || strings.Contains(h.Get("Location"), "login_error") || !strings.Contains(strings.Join(h.Values("Set-Cookie"), ";"), "averitor_bootstrap") {
		t.Errorf("convite no alfa = %d %q cookies=%v", code, h.Get("Location"), h.Values("Set-Cookie"))
	}
	if code, _, h := m.do(t, "GET", m.host("alfa"), path, ""); code != 302 || !strings.Contains(h.Get("Location"), "login_error") {
		t.Errorf("o convite não pode valer duas vezes: %d %q", code, h.Get("Location"))
	}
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

	// sessão de suporte: o super admin entra no beta com um ticket de uso único, aparece como "Suporte da plataforma" e é auditado
	if code, _, _ := m.do(t, "POST", central, "/api/v1/central/tenants/"+idB+"/support-session", `{"reason":""}`, root); code != 400 {
		t.Errorf("suporte sem motivo = %d", code)
	}
	code, body, _ := m.do(t, "POST", central, "/api/v1/central/tenants/"+idB+"/support-session", `{"reason":"ajudar o admin com o login"}`, root)
	if code != 201 {
		t.Fatalf("abrir suporte = %d %s", code, body)
	}
	var sup struct{ SessionID, URL string }
	_ = json.Unmarshal([]byte(body), &sup)
	entry := strings.TrimPrefix(sup.URL, "http://beta.acme.test")
	if !strings.HasPrefix(entry, "/auth/support?ticket=") {
		t.Fatalf("url do suporte = %q", sup.URL)
	}
	if code, _, h := m.do(t, "GET", m.host("alfa"), entry, ""); code != 302 || !strings.Contains(h.Get("Location"), "login_error") {
		t.Errorf("o ticket do beta no alfa = %d %q", code, h.Get("Location"))
	}
	code, _, h = m.do(t, "GET", m.host("beta"), entry, "")
	var supportCookie *http.Cookie
	for _, c := range (&http.Response{Header: h}).Cookies() {
		if c.Name == auth.CookieName {
			supportCookie = c
		}
	}
	if code != 302 || supportCookie == nil {
		t.Fatalf("entrar com o ticket = %d %v", code, h)
	}
	if code, _, _ := m.do(t, "GET", m.host("beta"), entry, ""); code != 302 {
		t.Errorf("o ticket usado de novo = %d", code)
	}
	if code, body, _ := m.do(t, "GET", m.host("beta"), "/api/v1/me", "", supportCookie); code != 200 || !strings.Contains(body, "Suporte da plataforma") || !strings.Contains(body, `"role":"admin"`) {
		t.Fatalf("/me do suporte = %d %s", code, body)
	}
	if code, body, _ := m.do(t, "GET", m.host("beta"), "/api/v1/users", "", cookieB); code != 200 || strings.Contains(body, "Suporte da plataforma") || strings.Contains(body, "plataforma.averitor.invalid") {
		t.Errorf("o usuário virtual do suporte não pode aparecer nas pessoas: %d %.300s", code, body)
	}
	if code, body, _ := m.do(t, "POST", m.host("beta"), "/api/v1/areas", `{"name":"Criada pelo suporte"}`, supportCookie); code/100 != 2 {
		t.Fatalf("o suporte cria uma área = %d %s", code, body)
	}
	code, body, _ = m.do(t, "GET", m.host("beta"), "/api/v1/audit", "", cookieB)
	if code != 200 || !strings.Contains(body, `"viaSupport":true`) || !strings.Contains(body, "Suporte da plataforma") || strings.Contains(body, "root@acme.test") {
		t.Errorf("auditoria do tenant = %d %.600s", code, body)
	}
	if code, body, _ := m.do(t, "GET", central, "/api/v1/central/audit?action=support.start", "", root); code != 200 || !strings.Contains(body, "support.start") || !strings.Contains(body, "ajudar o admin com o login") {
		t.Errorf("auditoria da central = %d %.400s", code, body)
	}
	if code, _, _ := m.do(t, "DELETE", central, "/api/v1/central/support-sessions/"+sup.SessionID, "", root); code != 204 {
		t.Errorf("encerrar o suporte = %d", code)
	}
	if code, _, _ := m.do(t, "GET", m.host("beta"), "/api/v1/me", "", supportCookie); code != 401 {
		t.Errorf("a sessão de suporte encerrada = %d", code)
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

// O caminho real de migração de uma instalação existente: sobe como standalone (migrando o banco antigo), converte pela linha de
// comando e volta como multi-tenant. O mesmo admin segue logado com o cookie antigo no subdomínio novo, os dados continuam lá e o
// endereço antigo redireciona.
func TestConvertedInstallationBootsAsMultiTenantKeepingSessionsAndData(t *testing.T) {
	if testing.Short() {
		t.Skip("sobe o servidor de verdade")
	}
	bin := buildServer(t)
	dataDir := t.TempDir()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	legacyfixture.Build(t, dataDir, key)
	issuer := fakeIssuer(t)
	docker := "DOCKER_HOST=unix://" + fakeDocker(t)
	secret := base64.StdEncoding.EncodeToString(key)

	start := func(env ...string) (*exec.Cmd, *bytes.Buffer, string) {
		addr := freePort(t)
		cmd := exec.Command(bin)
		cmd.Env = append(append(os.Environ(), "LISTEN_ADDR="+addr, "DATA_DIR="+dataDir, "SECRET_KEY="+secret, "BOOTSTRAP_ADMIN_EMAIL=admin@acme.com",
			docker, "GOMEMLIMIT="), env...)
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
				return cmd, logs, addr
			}
			if time.Now().After(deadline) {
				t.Fatalf("o servidor não subiu: %v\n%s", err, logs.String())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// 1) sobe como standalone: migra o banco antigo para o primeiro tenant e abre a sessão do admin
	cmd1, _, addr1 := start("PUBLIC_URL=http://averitor.acme.test:1", "OIDC_ISSUER="+issuer.URL, "OIDC_CLIENT_ID=x", "OIDC_CLIENT_SECRET=y")
	ctx := context.Background()
	files, _ := filepath.Glob(filepath.Join(dataDir, "tenants", "*", "tenant.db"))
	if len(files) != 1 {
		t.Fatalf("bancos de tenant: %v", files)
	}
	d, err := db.Open(ctx, files[0])
	if err != nil {
		t.Fatal(err)
	}
	org, _ := orgctx.EnsureDefault(ctx, d, "Averitor")
	admin, err := users.New(d).GetByEmail(ctx, org.OrgID, "admin@acme.com")
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := auth.NewSessions(d, key, time.Hour).Create(ctx, admin.ID, "teste")
	if err != nil {
		t.Fatal(err)
	}
	var appsBefore int
	_ = d.Read.QueryRow(`SELECT COUNT(*) FROM apps`).Scan(&appsBefore)
	d.Close()
	_ = addr1
	_ = cmd1.Process.Kill()
	_, _ = cmd1.Process.Wait()

	// 2) converte pela linha de comando
	port := strings.Split(freePort(t), ":")[1]
	loginFile := filepath.Join(t.TempDir(), "login.json")
	if err := os.WriteFile(loginFile, []byte(`{"issuer":"`+issuer.URL+`","clientId":"central","clientSecret":"s3gredo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	conv := exec.Command(bin, "convert-to-multi-tenant", "--central-url", "http://central.acme.test:"+port, "--slug", "matriz", "--by", "root@acme.test", "--login-provider", loginFile)
	conv.Env = append(os.Environ(), "DATA_DIR="+dataDir, "SECRET_KEY="+secret, "PUBLIC_URL=http://averitor.acme.test:1", "TENANT_DOMAIN=acme.test", "BOOTSTRAP_ADMIN_EMAIL=admin@acme.com", "OIDC_ISSUER="+issuer.URL, "OIDC_CLIENT_ID=x", "OIDC_CLIENT_SECRET=y", docker)
	if out, err := conv.CombinedOutput(); err != nil {
		t.Fatalf("converter: %v\n%s", err, out)
	}

	// 3) sobe como multi-tenant com PUBLIC_URL na central
	_, logs, addr := start("PUBLIC_URL=http://central.acme.test:"+port, "TENANT_DOMAIN=acme.test", "BOOTSTRAP_TOKEN=token-de-primeiro-acesso-123")
	m := &multiServer{addr: addr, key: key, dir: dataDir, logs: logs}
	// a conversão encerra as sessões (o cookie é por host e o endereço mudou): quem entra de novo pelo subdomínio usa a mesma conta
	if code, _, _ := m.do(t, "GET", m.host("matriz"), "/api/v1/me", "", &http.Cookie{Name: auth.CookieName, Value: value}); code != 401 {
		t.Errorf("a sessão anterior à conversão deveria ter sido encerrada: %d", code)
	}
	d2, err := db.Open(ctx, files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	value2, _, err := auth.NewSessions(d2, key, time.Hour).Create(ctx, admin.ID, "teste")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: auth.CookieName, Value: value2}

	code, body, _ := m.do(t, "GET", m.host("matriz"), "/api/v1/me", "", cookie)
	if code != 200 || !strings.Contains(body, "admin@acme.com") {
		t.Fatalf("o admin no subdomínio novo = %d %s\n%s", code, body, logs.String())
	}
	if code, body, _ := m.do(t, "GET", m.host("matriz"), "/api/v1/apps", "", cookie); code != 200 || strings.Count(body, `"id"`) < appsBefore {
		t.Errorf("apps no subdomínio novo = %d (esperava ao menos %d) %.200s", code, appsBefore, body)
	}
	if code, _, h := m.do(t, "GET", "averitor.acme.test:1", "/admin", ""); code != 308 || !strings.Contains(h.Get("Location"), "matriz.acme.test") {
		t.Errorf("o endereço antigo deve redirecionar: %d %q", code, h.Get("Location"))
	}
	if code, _, _ := m.do(t, "GET", m.host("central"), "/api/v1/central/me", ""); code != 401 {
		t.Errorf("a central sem sessão = %d", code)
	}
}
