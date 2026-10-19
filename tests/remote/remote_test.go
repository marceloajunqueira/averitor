package remote

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHealthz(t *testing.T) {
	cfg := loadConfig()
	if cfg.URL == "" {
		t.Skip("defina AVERITOR_TEST_URL (veja tests/remote/README.md)")
	}
	c, _ := newClient(cfg.URL)
	r := c.mustDo(t, http.MethodGet, "/healthz", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("/healthz = %d %.200s", r.Status, r.Body)
	}
}

func TestAPIRequiresASession(t *testing.T) {
	cfg := loadConfig()
	if cfg.URL == "" {
		t.Skip("defina AVERITOR_TEST_URL (veja tests/remote/README.md)")
	}
	c, _ := newClient(cfg.URL)
	for _, path := range []string{"/api/v1/me", "/api/v1/apps", "/api/v1/settings", "/api/v1/operations", "/api/v1/my/apps"} {
		if r := c.mustDo(t, http.MethodGet, path, nil); r.Status != http.StatusUnauthorized {
			t.Errorf("GET %s sem sessão = %d, esperado 401", path, r.Status)
		}
	}
}

func TestAdminSession(t *testing.T) {
	c, _ := admin(t)
	var me struct {
		User struct {
			Email, Role string
		} `json:"user"`
	}
	r := c.mustDo(t, http.MethodGet, "/api/v1/me", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("/api/v1/me = %d %.200s", r.Status, r.Body)
	}
	r.JSON(t, &me)
	if me.User.Role != "admin" {
		t.Fatalf("a sessão deveria ser de admin: %+v", me.User)
	}
}

// Rotas de leitura do painel do admin: todas respondem 200 com JSON.
func TestAdminReadEndpoints(t *testing.T) {
	c, _ := admin(t)
	for _, path := range []string{
		"/api/v1/areas", "/api/v1/apps", "/api/v1/recipes", "/api/v1/recipes/agents", "/api/v1/connections",
		"/api/v1/ai-keys", "/api/v1/alerts", "/api/v1/audit", "/api/v1/queue", "/api/v1/users", "/api/v1/folders",
		"/api/v1/branding", "/api/v1/security", "/api/v1/gateway/status", "/api/v1/my/apps", "/api/v1/operations/history",
	} {
		r := c.mustDo(t, http.MethodGet, path, nil)
		if r.Status != http.StatusOK {
			t.Errorf("GET %s = %d %.200s", path, r.Status, r.Body)
			continue
		}
		var v any
		r.JSON(t, &v)
	}
}

func TestCrossOriginWritesAreRejected(t *testing.T) {
	c, _ := admin(t)
	// nome vazio: se o pedido passasse, a API recusaria de qualquer forma e nada seria criado
	r, err := c.do(http.MethodPost, "/api/v1/areas", map[string]string{"name": ""}, map[string]string{"Origin": "https://evil.example"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != http.StatusForbidden {
		t.Fatalf("escrita de outra origem = %d, esperado 403", r.Status)
	}
}

func TestSettingsExposeTheDefaultResources(t *testing.T) {
	c, _ := admin(t)
	var st map[string]any
	c.mustDo(t, http.MethodGet, "/api/v1/settings", nil).JSON(t, &st)
	for _, k := range []string{"defaultMemoryMB", "defaultCpus", "defaultDiskMB"} {
		if v, ok := st[k].(float64); !ok || v <= 0 {
			t.Errorf("settings.%s = %v: a instância está numa versão sem os recursos padrão?", k, st[k])
		}
	}
}

func TestOperationsShowEachWorkspaceLimits(t *testing.T) {
	c, _ := admin(t)
	var ops struct {
		Server     map[string]any `json:"server"`
		Workspaces []struct {
			AppName       string `json:"appName"`
			State         string `json:"state"`
			MemLimitBytes int64  `json:"memLimitBytes"`
			DiskLimit     int64  `json:"diskLimitBytes"`
			CPULimit      int64  `json:"cpuLimitMillis"`
		} `json:"workspaces"`
	}
	c.mustDo(t, http.MethodGet, "/api/v1/operations", nil).JSON(t, &ops)
	if ops.Server == nil {
		t.Fatal("a resposta não traz o servidor")
	}
	for _, w := range ops.Workspaces {
		if w.MemLimitBytes <= 0 || w.DiskLimit <= 0 || w.CPULimit <= 0 {
			t.Errorf("%s: limites incompletos %+v", w.AppName, w)
		}
	}
}

// ---- cenários que alteram dados (AVERITOR_TEST_MUTATE=1) ----

func TestSettingsRoundTripAndValidation(t *testing.T) {
	c, cfg := admin(t)
	mutating(t, cfg)
	var orig map[string]any
	c.mustDo(t, http.MethodGet, "/api/v1/settings", nil).JSON(t, &orig)
	t.Cleanup(func() { // devolve exatamente o que havia
		if r, err := c.do(http.MethodPut, "/api/v1/settings", orig, nil); err != nil || r.Status != http.StatusOK {
			t.Errorf("não foi possível restaurar as configurações: %v %v", r.Status, err)
		}
	})

	next := map[string]any{}
	for k, v := range orig {
		next[k] = v
	}
	next["defaultMemoryMB"], next["defaultCpus"], next["defaultDiskMB"] = 3000, 1.5, 4096
	if r := c.mustDo(t, http.MethodPut, "/api/v1/settings", next); r.Status != http.StatusOK {
		t.Fatalf("PUT settings = %d %.200s", r.Status, r.Body)
	}
	var got map[string]any
	c.mustDo(t, http.MethodGet, "/api/v1/settings", nil).JSON(t, &got)
	if got["defaultMemoryMB"] != float64(3000) || got["defaultCpus"] != 1.5 || got["defaultDiskMB"] != float64(4096) {
		t.Fatalf("não gravou os padrões: %v %v %v", got["defaultMemoryMB"], got["defaultCpus"], got["defaultDiskMB"])
	}

	for field, bad := range map[string]any{"defaultMemoryMB": 100, "defaultCpus": 0.01, "defaultDiskMB": 10} {
		in := map[string]any{}
		for k, v := range orig {
			in[k] = v
		}
		in[field] = bad
		r := c.mustDo(t, http.MethodPut, "/api/v1/settings", in)
		if r.Status != http.StatusBadRequest || !strings.Contains(string(r.Body), field) {
			t.Errorf("%s=%v deveria dar 400 apontando o campo: %d %.200s", field, bad, r.Status, r.Body)
		}
	}
}

func TestAreaLifecycle(t *testing.T) {
	c, cfg := admin(t)
	mutating(t, cfg)
	name := uniqueName("area")
	r := c.mustDo(t, http.MethodPost, "/api/v1/areas", map[string]string{"name": name})
	if r.Status != http.StatusCreated {
		t.Fatalf("criar área = %d %.200s", r.Status, r.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	r.JSON(t, &created)
	t.Cleanup(func() { _, _ = c.do(http.MethodDelete, "/api/v1/areas/"+created.ID, nil, nil) })

	var list []struct{ ID, Name string }
	c.mustDo(t, http.MethodGet, "/api/v1/areas", nil).JSON(t, &list)
	found := false
	for _, a := range list {
		found = found || a.ID == created.ID
	}
	if !found {
		t.Fatalf("a área %s não aparece na lista", name)
	}
	if r := c.mustDo(t, http.MethodDelete, "/api/v1/areas/"+created.ID, nil); r.Status/100 != 2 {
		t.Fatalf("apagar área = %d %.200s", r.Status, r.Body)
	}
}

// Fluxo do ambiente de edição de um app que já existe na instância (AVERITOR_TEST_APP_ID): abre, confere os limites,
// o resumo de "Publicar alterações", as variáveis do teste com reinício da prévia, e desliga.
func TestWorkspaceLifecycle(t *testing.T) {
	c, cfg := admin(t)
	mutating(t, cfg)
	if cfg.AppID == "" {
		t.Skip("defina AVERITOR_TEST_APP_ID com o id de um app de teste já criado")
	}
	app := "/api/v1/my/apps/" + cfg.AppID
	t.Cleanup(func() { _, _ = c.do(http.MethodPost, "/api/v1/apps/"+cfg.AppID+"/workspace/stop", nil, nil) })

	if r := c.mustDo(t, http.MethodPost, app+"/open", nil); r.Status != http.StatusOK {
		t.Fatalf("abrir o ambiente = %d %.300s", r.Status, r.Body)
	}
	waitRunning(t, c, app)

	var ops struct {
		Workspaces []struct {
			AppID         string `json:"appId"`
			State         string `json:"state"`
			MemLimitBytes int64  `json:"memLimitBytes"`
		} `json:"workspaces"`
	}
	c.mustDo(t, http.MethodGet, "/api/v1/operations", nil).JSON(t, &ops)
	seen := false
	for _, w := range ops.Workspaces {
		if w.AppID == cfg.AppID {
			seen = true
			if w.State != "running" || w.MemLimitBytes <= 0 {
				t.Errorf("painel Operação = %+v", w)
			}
		}
	}
	if !seen {
		t.Error("o app não aparece no painel Operação")
	}

	var ch map[string]any
	r := c.mustDo(t, http.MethodGet, app+"/changes", nil)
	if r.Status != http.StatusOK {
		t.Fatalf("changes = %d %.200s", r.Status, r.Body)
	}
	r.JSON(t, &ch)
	for _, k := range []string{"files", "count", "ahead", "commits", "loose"} {
		if _, ok := ch[k]; !ok {
			t.Errorf("changes sem o campo %q: %v", k, ch)
		}
	}

	var before struct {
		Vars []map[string]any `json:"vars"`
	}
	c.mustDo(t, http.MethodGet, app+"/local-env", nil).JSON(t, &before)
	t.Cleanup(func() { _, _ = c.do(http.MethodPut, app+"/local-env", map[string]any{"vars": before.Vars}, nil) })
	put := c.mustDo(t, http.MethodPut, app+"/local-env", map[string]any{"vars": append(before.Vars, map[string]any{"name": "ZZ_REMOTE_TEST", "value": "1"})})
	if put.Status != http.StatusOK || !strings.Contains(string(put.Body), "ZZ_REMOTE_TEST") {
		t.Fatalf("salvar variáveis = %d %.200s", put.Status, put.Body)
	}

	rs := c.mustDo(t, http.MethodPost, app+"/preview/restart", nil)
	if rs.Status != http.StatusOK {
		t.Fatalf("reiniciar a prévia = %d %.200s", rs.Status, rs.Body)
	}
	var pv struct {
		State string `json:"state"`
	}
	rs.JSON(t, &pv)
	switch pv.State {
	case "starting", "running", "unconfigured", "failed":
	default:
		t.Errorf("estado da prévia = %q", pv.State)
	}
}

// waitRunning espera o ambiente ligar (pode haver fila e baixar a imagem).
func waitRunning(t *testing.T, c *client, app string) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Minute)
	for {
		r := c.mustDo(t, http.MethodGet, app+"/status", nil)
		if r.Status != http.StatusOK {
			t.Fatalf("status = %d %.300s", r.Status, r.Body)
		}
		var st struct {
			State string `json:"state"`
		}
		r.JSON(t, &st)
		if st.State == "running" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("o ambiente não ligou em 6 min (último estado: %q)", st.State)
		}
		time.Sleep(3 * time.Second)
	}
}
