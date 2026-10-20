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
	"github.com/averitor/averitor/internal/users"
)

type bootedServer struct {
	base   string
	cookie *http.Cookie
	logs   *bytes.Buffer
	dir    string
}

// bootServer sobe o binário de verdade sobre uma instalação anterior à 004 (que a subida converte) com o Docker imitado.
func bootServer(t *testing.T, bin string, extraEnv ...string) *bootedServer {
	t.Helper()
	dataDir := t.TempDir()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	legacyfixture.Build(t, dataDir, key)
	issuer := fakeIssuer(t)
	addr := freePort(t)
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+addr, "PUBLIC_URL=http://"+addr, "DATA_DIR="+dataDir,
		"SECRET_KEY="+base64.StdEncoding.EncodeToString(key), "BOOTSTRAP_ADMIN_EMAIL=admin@acme.com",
		"OIDC_ISSUER="+issuer.URL, "OIDC_CLIENT_ID=x", "OIDC_CLIENT_SECRET=y",
		"DOCKER_HOST=unix://"+fakeDocker(t), "GOMEMLIMIT=",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	logs := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	base := "http://" + addr
	deadline := time.Now().Add(30 * time.Second)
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
	ctx := context.Background()
	files, _ := filepath.Glob(filepath.Join(dataDir, "tenants", "*", "tenant.db"))
	if len(files) != 1 {
		t.Fatalf("esperava um banco de tenant, achei %v\n%s", files, logs.String())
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
	return &bootedServer{base: base, cookie: &http.Cookie{Name: auth.CookieName, Value: cookie}, logs: logs, dir: dataDir}
}

func (s *bootedServer) get(t *testing.T, url string, withCookie bool) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if withCookie {
		req.AddCookie(s.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func buildServer(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "averitor")
	build := exec.Command("go", "build", "-o", bin, "./cmd/averitor")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("não foi possível compilar o servidor: %v\n%s", err, out)
	}
	return bin
}

// Com AI_PROXY=1 o servidor real abre o listener do proxy e o relatório diz que ele está ligado; sem a flag, nada disso existe.
func TestServerBootsWithAndWithoutTheAIProxy(t *testing.T) {
	if testing.Short() {
		t.Skip("sobe o servidor de verdade")
	}
	bin := buildServer(t)

	off := bootServer(t, bin)
	if code, body := off.get(t, off.base+"/api/v1/ai/usage", true); code != 200 || !strings.Contains(body, `"enabled":false`) {
		t.Fatalf("sem a flag: %d %s", code, body)
	}
	if strings.Contains(off.logs.String(), "proxy de IA ouvindo") {
		t.Error("sem AI_PROXY o proxy não pode subir")
	}

	proxyAddr := freePort(t)
	on := bootServer(t, bin, "AI_PROXY=1", "AI_PROXY_ADDR="+proxyAddr)
	if code, body := on.get(t, on.base+"/api/v1/ai/usage", true); code != 200 || !strings.Contains(body, `"enabled":true`) || !strings.Contains(body, `"calls":0`) {
		t.Fatalf("com a flag: %d %s", code, body)
	}
	px := "http://" + proxyAddr
	if code, body := on.get(t, px+"/healthz", false); code != 200 || body != "ok" {
		t.Errorf("saúde do proxy = %d %q", code, body)
	}
	// sem credencial, o erro vem no formato da OpenAI; nada chega a um provedor
	req, _ := http.NewRequest("POST", px+"/v1/chat/completions", strings.NewReader(`{"model":"m"}`))
	req.Header.Set("Authorization", "Bearer sk-qualquer-coisa")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Error struct{ Code string }
	}
	_ = json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 401 || e.Error.Code != "ai.credential_invalid" {
		t.Errorf("sem credencial = %d %s", resp.StatusCode, e.Error.Code)
	}
	// o proxy não responde pelo portal, nem o portal pelo proxy
	if code, _ := on.get(t, px+"/api/v1/me", false); code != 404 {
		t.Errorf("o proxy não deve servir rotas do portal: %d", code)
	}
	// (o portal devolve a página inicial para caminhos que não conhece; o que não pode é responder como proxy)
	if _, body := on.get(t, on.base+"/v1/chat/completions", false); strings.Contains(body, "ai.") || !strings.Contains(strings.ToLower(body), "<html") {
		t.Errorf("o portal não deve servir o proxy: %.120s", body)
	}
}
