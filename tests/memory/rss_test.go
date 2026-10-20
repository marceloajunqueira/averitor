// Package memory verifica o orçamento de memória do Averitor (princípio I da constituição: menos de 512 MB).
package memory

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

const budget = 512 << 20

func rssOf(pid int) uint64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			f := strings.Fields(l)
			kb, _ := strconv.ParseUint(f[1], 10, 64)
			return kb * 1024
		}
	}
	return 0
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("go.mod não encontrado")
	return ""
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// fakeIssuer responde só à descoberta OIDC, o suficiente para o servidor subir.
func fakeIssuer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
				"jwks_uri": base + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/jwks":
			_, _ = w.Write([]byte(`{"keys":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// seed cria 200 usuários e 500 apps em 10 áreas, todos com o ambiente em pausa.
func seed(t *testing.T, dataDir string, key []byte) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(dataDir, "averitor.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	org, err := orgctx.EnsureDefault(ctx, d, "Averitor")
	if err != nil {
		t.Fatal(err)
	}
	sl, _ := secrets.New(key)
	conns := connections.New(d, sl, nil)
	repo, _ := conns.Create(ctx, org.OrgID, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	pub, _ := conns.Create(ctx, org.OrgID, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	rr, ar, us, ap := recipes.NewRepo(d), areas.NewRepo(d), users.New(d), apps.NewRepo(d)
	rec, ver, err := rr.Create(ctx, org.OrgID, "Padrão", recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: strings.Repeat("regra\n", 400)})
	if err != nil {
		t.Fatal(err)
	}
	var areaIDs []string
	for i := 0; i < 10; i++ {
		a, err := ar.Create(ctx, org.OrgID, fmt.Sprintf("Área %d", i))
		if err != nil {
			t.Fatal(err)
		}
		areaIDs = append(areaIDs, a.ID)
	}
	_ = rr.SetAreas(ctx, rec.ID, areaIDs)
	for i := 0; i < 200; i++ {
		u, err := us.Create(ctx, org.OrgID, fmt.Sprintf("pessoa%d@acme.com", i), fmt.Sprintf("Pessoa %d", i), users.RoleUser)
		if err != nil {
			t.Fatal(err)
		}
		_ = ar.AddMember(ctx, areaIDs[i%10], u.ID)
	}
	for i := 0; i < 500; i++ {
		app := &apps.App{OrgID: org.OrgID, AreaID: areaIDs[i%10], RecipeID: rec.ID, RecipeVersionID: ver.ID, Name: fmt.Sprintf("app%03d", i),
			RepoRef: `{"owner":"acme","repo":"x","sshUrl":"ssh://git@gitea/x.git"}`, PublisherRef: `{"appUuid":"u"}`}
		if err := ap.Create(ctx, app); err != nil {
			t.Fatal(err)
		}
		if err := ap.CreateWorkspace(ctx, &apps.Workspace{OrgID: org.OrgID, AppID: app.ID, DataPath: "/data/workspaces/" + app.ID, State: apps.StateStopped}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestServerStaysUnderMemoryBudgetWithSeededDataAndScanning(t *testing.T) {
	if testing.Short() {
		t.Skip("teste de orçamento de memória é lento")
	}
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "averitor")
	build := exec.Command("go", "build", "-o", bin, "./cmd/averitor")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("não foi possível compilar o servidor: %v\n%s", err, out)
	}

	dataDir := t.TempDir()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	seed(t, dataDir, key)

	issuer := fakeIssuer(t)
	addr := freePort(t)
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+addr, "PUBLIC_URL=http://"+addr, "DATA_DIR="+dataDir,
		"SECRET_KEY="+base64.StdEncoding.EncodeToString(key), "BOOTSTRAP_ADMIN_EMAIL=admin@acme.com",
		"OIDC_ISSUER="+issuer.URL, "OIDC_CLIENT_ID=x", "OIDC_CLIENT_SECRET=y",
		"DOCKER_HOST=unix://"+fakeDocker(t), "GOMEMLIMIT=",
	)
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	base := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("o servidor não subiu: %v\n%s", err, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}

	// sessão do admin criada direto no banco do tenant (o servidor migrou o averitor.db e já semeou o admin da instalação)
	ctx := context.Background()
	files, _ := filepath.Glob(filepath.Join(dataDir, "tenants", "*", "tenant.db"))
	if len(files) != 1 {
		t.Fatalf("esperava um banco de tenant depois da migração, achei %v\n%s", files, logs.String())
	}
	d, err := db.Open(ctx, files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	org, _ := orgctx.EnsureDefault(ctx, d, "Averitor")
	admin, err := users.New(d).GetByEmail(ctx, org.OrgID, "admin@acme.com")
	if err != nil {
		t.Fatal(err)
	}
	cookie, _, err := auth.NewSessions(d, key, time.Hour).Create(ctx, admin.ID, "teste")
	if err != nil {
		t.Fatal(err)
	}

	// carga: telas do admin com os 500 apps, vários clientes ao mesmo tempo
	paths := []string{"/api/v1/apps", "/api/v1/users", "/api/v1/areas", "/api/v1/recipes", "/api/v1/operations", "/api/v1/alerts", "/api/v1/audit", "/api/v1/security"}
	var wg sync.WaitGroup
	var failures sync.Map
	for c := 0; c < 8; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				for _, p := range paths {
					req, _ := http.NewRequest("GET", base+p, nil)
					req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						failures.Store(p, err)
						continue
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if resp.StatusCode != 200 {
						failures.Store(p, resp.Status)
					}
				}
			}
		}()
	}

	// varredura de segredos ativa ao mesmo tempo: o filho de vida curta também conta no orçamento
	scanDir := t.TempDir()
	for i := 0; i < 300; i++ {
		_ = os.WriteFile(filepath.Join(scanDir, fmt.Sprintf("f%03d.py", i)), []byte(strings.Repeat("x = 1  # linha de código\n", 200)), 0o644)
	}
	scan := exec.Command(bin, "scan", scanDir)
	scan.Env = append(os.Environ(), "GOMEMLIMIT=200000000B", "GOGC=50")
	var scanOut bytes.Buffer
	scan.Stdout = &scanOut
	if err := scan.Start(); err != nil {
		t.Fatal(err)
	}
	var peakServer, peakScan uint64
	done := make(chan struct{})
	go func() { _ = scan.Wait(); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(50 * time.Millisecond):
		}
		if r := rssOf(cmd.Process.Pid); r > peakServer {
			peakServer = r
		}
		if r := rssOf(scan.Process.Pid); r > peakScan {
			peakScan = r
		}
	}
	wg.Wait()
	if r := rssOf(cmd.Process.Pid); r > peakServer {
		peakServer = r
	}
	failures.Range(func(k, v any) bool { t.Errorf("%v falhou: %v", k, v); return true })

	total := peakServer + peakScan
	t.Logf("RSS do servidor: %d MB; pico do subprocesso de varredura: %d MB; total: %d MB (orçamento: %d MB)",
		peakServer>>20, peakScan>>20, total>>20, budget>>20)
	if total >= budget {
		t.Fatalf("o orçamento de memória foi estourado: %d MB >= %d MB\n%s", total>>20, budget>>20, logs.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(scanOut.String()), "[") {
		t.Fatalf("a varredura não devolveu JSON: %q", scanOut.String())
	}
	if p := os.Getenv("MEM_REPORT"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%s servidor=%dMB varredura=%dMB total=%dMB\n", time.Now().Format("2006-01-02"), peakServer>>20, peakScan>>20, total>>20)
			f.Close()
		}
	}
}

// fakeDocker sobe uma API Docker mínima em um socket unix: o Averitor exige o Docker para subir, mas este teste
// só mede memória (nenhum ambiente é criado).
func fakeDocker(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("API-Version", "1.47")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			_, _ = w.Write([]byte("OK"))
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = w.Write([]byte("[]"))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"não existe"}`))
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}
