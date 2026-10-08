package memory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/gateway"
)

const gatewayBudget = 64 << 20

// O gateway é um processo à parte e precisa caber em menos de 64 MB com 500 hosts de apps (meta de plan.md); o
// GOMEMLIMIT é o do compose.coolify.yaml.
func TestGatewayStaysUnderItsMemoryBudgetWithManyHosts(t *testing.T) {
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "craftero")
	build := exec.Command("go", "build", "-o", bin, "./cmd/craftero")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("não foi possível compilar o servidor: %v\n%s", err, out)
	}

	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("ok ", 500))
	}))
	defer app.Close()

	const token, secret = "token-do-gateway-1234", "chave-do-gateway-com-mais-de-32-bytes!"
	routes := map[string]gateway.Route{}
	var hosts []string
	for i := 0; i < 500; i++ {
		host := fmt.Sprintf("app%03d.apps.acme.com", i)
		emails := make([]string, 50)
		for j := range emails {
			emails[j] = fmt.Sprintf("pessoa%02d@acme.com", j)
		}
		routes[host] = gateway.Route{AppID: fmt.Sprintf("a%03d", i), Visibility: gateway.VisibilityProtected, Upstream: app.URL, Emails: emails}
		hosts = append(hosts, host)
	}
	snap := &gateway.Snapshot{Version: 1, SessionHours: 8, RevocationMinutes: 5, Routes: routes}
	tag := gateway.ETagOf(snap)
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/internal/gateway/heartbeat" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("If-None-Match") == tag {
			time.Sleep(time.Second)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", tag)
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer control.Close()

	addr := freePort(t)
	cmd := exec.Command(bin, "gateway")
	cmd.Env = append(os.Environ(),
		"CRAFTERO_GATEWAY_LISTEN="+addr, "CRAFTERO_GATEWAY_CONTROL_URL="+control.URL, "CRAFTERO_GATEWAY_CONSOLE_URL=https://craftero.acme.com",
		"CRAFTERO_GATEWAY_TOKEN="+token, "CRAFTERO_GATEWAY_KEY="+secret, "CRAFTERO_GATEWAY_SECURE_COOKIES=false",
		"CRAFTERO_GATEWAY_DATA_DIR="+t.TempDir(), "GOMEMLIMIT=48MiB",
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
		resp, err := http.Get(base + "/_craftero/health")
		if err == nil {
			var h struct{ Version int64 }
			_ = json.NewDecoder(resp.Body).Decode(&h)
			resp.Body.Close()
			if h.Version > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("o gateway não carregou o snapshot: %v\n%s", err, logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}

	keys, err := gateway.NewKeys([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 16}}
	var wg sync.WaitGroup
	var failures sync.Map
	var peak uint64
	var mu sync.Mutex
	for c := 0; c < 8; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				host := hosts[(c*200+i)%len(hosts)]
				value, _ := keys.SignCookie(gateway.Session{Host: host, Email: "pessoa07@acme.com", Name: "Pessoa", IAt: time.Now(), Exp: time.Now().Add(time.Hour)})
				req, _ := http.NewRequest("GET", base+"/pagina", nil)
				req.Host = host
				req.AddCookie(&http.Cookie{Name: gateway.CookieName(false), Value: value})
				resp, err := client.Do(req)
				if err != nil {
					failures.Store(host, err)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 {
					failures.Store(host, resp.Status)
				}
				if i%20 == 0 {
					if r := rssOf(cmd.Process.Pid); r > 0 {
						mu.Lock()
						if r > peak {
							peak = r
						}
						mu.Unlock()
					}
				}
			}
		}(c)
	}
	wg.Wait()
	if r := rssOf(cmd.Process.Pid); r > peak {
		peak = r
	}
	failures.Range(func(k, v any) bool { t.Errorf("%v falhou: %v", k, v); return true })
	t.Logf("RSS do gateway com 500 hosts: %d MB (meta: %d MB)", peak>>20, gatewayBudget>>20)
	if peak >= gatewayBudget {
		t.Fatalf("o gateway estourou o orçamento: %d MB >= %d MB\n%s", peak>>20, gatewayBudget>>20, logs.String())
	}
}
