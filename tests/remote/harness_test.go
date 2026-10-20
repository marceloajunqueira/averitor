package remote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeAveritor imita as rotas que a suíte usa, para testar a própria suíte (login, cookie, validações e limpeza) sem uma
// instância real.
func fakeAveritor(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	settings := map[string]any{"defaultMemoryMB": 2048.0, "defaultCpus": 1.0, "defaultDiskMB": 2048.0, "language": "pt-BR"}
	areas := map[string]string{}
	var localVars []any = []any{}
	stopped := 0

	write := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /auth/setup", func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]bool{"available": true}) })
	mux.HandleFunc("POST /auth/setup", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Token != "segredo-de-teste" {
			write(w, 401, map[string]any{"error": map[string]string{"code": "setup.invalid"}})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "averitor_session", Value: "s1", Path: "/", HttpOnly: true})
		w.WriteHeader(204)
	})
	authed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if o := r.Header.Get("Origin"); o != "" && !strings.HasSuffix(o, r.Host) {
				write(w, 403, map[string]any{"error": map[string]string{"code": "forbidden"}})
				return
			}
			if c, err := r.Cookie("averitor_session"); err != nil || c.Value != "s1" {
				write(w, 401, map[string]any{"error": map[string]string{"code": "unauthorized"}})
				return
			}
			mu.Lock()
			defer mu.Unlock()
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/v1/me", authed(func(w http.ResponseWriter, _ *http.Request) {
		write(w, 200, map[string]any{"user": map[string]string{"email": "admin@acme.com", "role": "admin"}})
	}))
	for _, p := range []string{"recipes", "recipes/agents", "connections", "ai-keys", "alerts", "audit", "users", "folders", "apps", "my/apps", "operations/history"} {
		mux.HandleFunc("GET /api/v1/"+p, authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, []any{}) }))
	}
	for _, p := range []string{"queue", "branding", "security", "gateway/status"} {
		mux.HandleFunc("GET /api/v1/"+p, authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]any{}) }))
	}
	mux.HandleFunc("GET /api/v1/settings", authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, settings) }))
	mux.HandleFunc("PUT /api/v1/settings", authed(func(w http.ResponseWriter, r *http.Request) {
		in := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		for field, min := range map[string]float64{"defaultMemoryMB": 256, "defaultCpus": 0.1, "defaultDiskMB": 100} {
			if v, _ := in[field].(float64); v < min {
				write(w, 400, map[string]any{"error": map[string]any{"code": "settings.invalid", "params": map[string]string{"field": field}}})
				return
			}
		}
		settings = in
		write(w, 200, settings)
	}))
	mux.HandleFunc("GET /api/v1/areas", authed(func(w http.ResponseWriter, _ *http.Request) {
		list := []map[string]string{}
		for id, name := range areas {
			list = append(list, map[string]string{"id": id, "name": name})
		}
		write(w, 200, list)
	}))
	mux.HandleFunc("POST /api/v1/areas", authed(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Name == "" {
			write(w, 400, map[string]any{"error": map[string]string{"code": "invalid"}})
			return
		}
		areas["a1"] = in.Name
		write(w, 201, map[string]string{"id": "a1", "name": in.Name})
	}))
	mux.HandleFunc("DELETE /api/v1/areas/{id}", authed(func(w http.ResponseWriter, r *http.Request) {
		delete(areas, r.PathValue("id"))
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /api/v1/operations", authed(func(w http.ResponseWriter, _ *http.Request) {
		write(w, 200, map[string]any{"server": map[string]any{"memBytes": 1}, "workspaces": []map[string]any{
			{"appId": "app1", "appName": "orcamento", "state": "running", "memLimitBytes": 2048 << 20, "diskLimitBytes": 2048 << 20, "cpuLimitMillis": 1000},
		}})
	}))
	mux.HandleFunc("POST /api/v1/my/apps/app1/open", authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]any{"started": true}) }))
	mux.HandleFunc("GET /api/v1/my/apps/app1/status", authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]string{"state": "running"}) }))
	mux.HandleFunc("GET /api/v1/my/apps/app1/changes", authed(func(w http.ResponseWriter, _ *http.Request) {
		write(w, 200, map[string]any{"files": []any{}, "count": 0, "ahead": 0, "commits": []string{}, "loose": false})
	}))
	mux.HandleFunc("GET /api/v1/my/apps/app1/local-env", authed(func(w http.ResponseWriter, _ *http.Request) { write(w, 200, map[string]any{"vars": localVars}) }))
	mux.HandleFunc("PUT /api/v1/my/apps/app1/local-env", authed(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Vars []any }
		_ = json.NewDecoder(r.Body).Decode(&in)
		localVars = in.Vars
		write(w, 200, map[string]any{"vars": localVars, "restarted": true})
	}))
	mux.HandleFunc("POST /api/v1/my/apps/app1/preview/restart", authed(func(w http.ResponseWriter, _ *http.Request) {
		write(w, 200, map[string]string{"state": "starting"})
	}))
	mux.HandleFunc("POST /api/v1/apps/app1/workspace/stop", authed(func(w http.ResponseWriter, _ *http.Request) { stopped++; w.WriteHeader(204) }))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &stopped
}

// A suíte inteira, com todos os cenários liberados, passa contra o servidor imitado, e as configurações voltam ao que eram.
func TestSuiteAgainstTheFakeInstance(t *testing.T) {
	srv, stopped := fakeAveritor(t)
	t.Setenv("AVERITOR_TEST_URL", srv.URL)
	t.Setenv("AVERITOR_TEST_BOOTSTRAP_TOKEN", "segredo-de-teste")
	t.Setenv("AVERITOR_TEST_SESSION_COOKIE", "") // um cookie real no ambiente tem precedência e quebraria o servidor imitado
	t.Setenv("AVERITOR_TEST_MUTATE", "1")
	t.Setenv("AVERITOR_TEST_APP_ID", "app1")
	for name, fn := range map[string]func(*testing.T){
		"Healthz": TestHealthz, "AdminSession": TestAdminSession, "SemSessao": TestAPIRequiresASession,
		"Leituras": TestAdminReadEndpoints, "OutraOrigem": TestCrossOriginWritesAreRejected,
		"PadroesExpostos": TestSettingsExposeTheDefaultResources, "Operacao": TestOperationsShowEachWorkspaceLimits,
		"Configuracoes": TestSettingsRoundTripAndValidation, "Area": TestAreaLifecycle, "Ambiente": TestWorkspaceLifecycle,
	} {
		t.Run(name, fn)
	}
	if *stopped == 0 {
		t.Error("o teste do ambiente deveria desligá-lo no final")
	}
	var final map[string]any
	c, _ := newClient(srv.URL)
	if _, err := c.setup("segredo-de-teste"); err != nil {
		t.Fatal(err)
	}
	c.mustDo(t, http.MethodGet, "/api/v1/settings", nil).JSON(t, &final)
	if final["defaultMemoryMB"] != 2048.0 || final["defaultCpus"] != 1.0 || final["defaultDiskMB"] != 2048.0 {
		t.Errorf("as configurações não voltaram ao que eram: %v", final)
	}
}

func TestWrongTokenIsReported(t *testing.T) {
	srv, _ := fakeAveritor(t)
	c, _ := newClient(srv.URL)
	if _, err := c.setup("errado"); err == nil {
		t.Fatal("token errado deveria dar erro")
	}
	// a sessão não foi aberta
	if r := c.mustDo(t, http.MethodGet, "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("me sem login = %d", r.Status)
	}
}
