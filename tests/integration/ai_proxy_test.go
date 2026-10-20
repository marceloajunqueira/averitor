package integration

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/aiproxy"
	"github.com/averitor/averitor/internal/recipes"
)

// proxyRig liga o proxy de IA de verdade ao serviço de ambientes de teste, com um provedor falso por trás.
type proxyRig struct {
	e     *wsEnv
	creds *aiproxy.Credentials
	rec   *aiproxy.Recorder
	proxy *httptest.Server
	stop  context.CancelFunc

	mu       sync.Mutex
	upstream []http.Header
}

type toUpstream struct{ to string }

func (u toUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host = "http", strings.TrimPrefix(u.to, "http://")
	return http.DefaultTransport.RoundTrip(r2)
}

func newProxyRig(t *testing.T, e *wsEnv) *proxyRig {
	t.Helper()
	r := &proxyRig{e: e}
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.upstream = append(r.upstream, req.Header.Clone())
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":300,"completion_tokens":100}}`))
	}))
	t.Cleanup(prov.Close)
	r.creds = &aiproxy.Credentials{DB: e.d}
	r.rec = &aiproxy.Recorder{DB: e.d, FlushEvery: 20 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	r.stop = cancel
	t.Cleanup(cancel)
	go r.rec.Run(ctx)
	srv := &aiproxy.Server{
		Creds: r.creds, Keys: e.ai, Events: r.rec, Transport: toUpstream{prov.URL},
		Tenant: func(prefix string) (string, bool) { return e.org, prefix == aiproxy.TenantPrefix(e.org) },
		Holder: func(c context.Context, _, ws string) string {
			if h, err := e.lock.Current(c, ws); err == nil && h != nil {
				return h.UserID
			}
			return ""
		},
	}
	r.proxy = httptest.NewServer(srv)
	t.Cleanup(r.proxy.Close)
	e.svc.AIProxy = &aiproxy.Delivery{Creds: r.creds, BaseURL: aiproxy.InternalURL(":8090")}
	return r
}

func (r *proxyRig) call(t *testing.T, token string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", r.proxy.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"oi"}]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

// readEnvironment junta tudo o que o ambiente recebe: variáveis, e o conteúdo de cada arquivo montado.
func readEnvironment(t *testing.T, e *wsEnv) string {
	t.Helper()
	spec := e.dock.started[e.app.ID]
	var sb strings.Builder
	sb.WriteString(strings.Join(spec.Env, "\n"))
	runDir := e.dock.LocalRunDir(e.app.ID)
	_ = filepath.Walk(runDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			sb.WriteString("\n--- " + filepath.Base(p) + "\n" + string(b))
		}
		return nil
	})
	return sb.String()
}

func TestWithTheProxyTheEnvironmentNeverGetsTheRealKeyAndEveryCallIsMeteredToWhoWasEditing(t *testing.T) {
	for _, agent := range []string{recipes.AgentOpenCode, recipes.AgentZoo} {
		t.Run(agent, func(t *testing.T) {
			e := newWSEnv(t)
			e.useAgent(t, agent)
			rig := newProxyRig(t, e)
			if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
				t.Fatal(err)
			}
			seen := readEnvironment(t, e)
			if strings.Contains(seen, "sk-super-secreta") {
				t.Fatalf("a chave real chegou ao ambiente (SC-008):\n%s", seen)
			}
			if !strings.Contains(seen, "http://averitor-ai:8090/v1") || strings.Contains(seen, "https://llm.acme.com") {
				t.Errorf("o agente deve apontar só para o proxy:\n%s", seen)
			}
			token := ""
			for _, f := range []string{"ai-key", "zoo-settings.json"} {
				if b, err := os.ReadFile(filepath.Join(e.dock.LocalRunDir(e.app.ID), f)); err == nil {
					if i := strings.Index(string(b), "avt_"); i >= 0 {
						token = strings.FieldsFunc(string(b)[i:], func(r rune) bool { return r == '"' || r == '\n' })[0]
					}
				}
			}
			if !strings.HasPrefix(token, "avt_"+aiproxy.TenantPrefix(e.org)+"_") {
				t.Fatalf("o ambiente deveria ter a credencial do proxy, achei %q", token)
			}

			// a chamada com a credencial chega ao provedor com a chave real e é medida para quem detém o editor
			if code := rig.call(t, token); code != 200 {
				t.Fatalf("chamada = %d", code)
			}
			rig.mu.Lock()
			got := rig.upstream[0].Get("Authorization")
			rig.mu.Unlock()
			if got != "Bearer sk-super-secreta" {
				t.Errorf("o provedor deveria receber a chave real: %q", got)
			}
			rig.stop()
			rig.rec.Wait()
			var user, app string
			var in, out int64
			if err := e.d.Read.QueryRow(`SELECT user_id, app_id, tokens_in, tokens_out FROM ai_usage_events`).Scan(&user, &app, &in, &out); err != nil {
				t.Fatal(err)
			}
			if user != e.maria.ID || app != e.app.ID || in != 300 || out != 100 {
				t.Errorf("evento: pessoa=%s app=%s in=%d out=%d", user, app, in, out)
			}

			// desligar o ambiente mata a credencial na hora
			if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "teste"); err != nil {
				t.Fatal(err)
			}
			if code := rig.call(t, token); code != 401 {
				t.Errorf("depois de desligar a credencial deveria ser recusada: %d", code)
			}
			// ligar de novo emite outra, diferente da antiga
			if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
				t.Fatal(err)
			}
			if again := readEnvironment(t, e); strings.Contains(again, token) {
				t.Error("a credencial antiga não pode ser reaproveitada")
			}
		})
	}
}

func TestWithoutTheProxyNothingChanges(t *testing.T) {
	e := newWSEnv(t)
	e.useAgent(t, recipes.AgentOpenCode)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	seen := readEnvironment(t, e)
	if !strings.Contains(seen, "sk-super-secreta") || !strings.Contains(seen, "https://llm.acme.com/v1") || strings.Contains(seen, "averitor-ai") {
		t.Errorf("sem AI_PROXY o ambiente recebe a chave como sempre:\n%s", seen)
	}
	var n int
	_ = e.d.Read.QueryRow(`SELECT COUNT(1) FROM ai_credentials`).Scan(&n)
	if n != 0 {
		t.Errorf("credenciais emitidas sem o proxy: %d", n)
	}
}
