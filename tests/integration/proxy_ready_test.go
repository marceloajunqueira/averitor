package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/recipes"
)

// readyUpstream responde só nos caminhos informados e guarda os caminhos sondados.
type readyUpstream struct {
	mu     sync.Mutex
	status map[string]int
	paths  []string
}

func (u *readyUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	u.paths = append(u.paths, r.URL.Path)
	code, ok := u.status[r.URL.Path]
	u.mu.Unlock()
	if !ok {
		code = http.StatusNotFound
	}
	w.WriteHeader(code)
}

func (u *readyUpstream) set(path string, code int) {
	u.mu.Lock()
	u.status[path] = code
	u.mu.Unlock()
}

func (u *readyUpstream) probed() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

func newReadyEnv(t *testing.T) (*proxyEnv, *readyUpstream) {
	t.Helper()
	e := newProxyEnv(t)
	up := &readyUpstream{status: map[string]int{}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	e.px.Recipes = recipes.NewRepo(e.d)
	e.px.Addr = func(string) string { return strings.TrimPrefix(srv.URL, "http://") }
	return e, up
}

func setAgent(t *testing.T, e *proxyEnv, agent string) {
	t.Helper()
	cfg := `{"agent":"` + agent + `"}`
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET editor_config=? WHERE id=?`, cfg, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
}

func TestReadyProbesTheCodeServerHealthPathForIDEAgents(t *testing.T) {
	e, up := newReadyEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	up.set("/healthz", http.StatusServiceUnavailable)
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), `"ready":false`) {
		t.Fatalf("ainda não pronto = %d %s", rr.Code, rr.Body)
	}
	up.set("/healthz", http.StatusOK)
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"ready":true`) {
		t.Fatalf("pronto = %d %s", rr.Code, rr.Body)
	}
	for _, p := range up.probed() {
		if p != "/healthz" {
			t.Fatalf("o code-server só pode ser sondado em /healthz: %v", up.probed())
		}
	}
}

func TestReadyProbesTheAgentPathForChatAgents(t *testing.T) {
	e, up := newReadyEnv(t)
	setAgent(t, e, recipes.AgentOpenCode)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	up.set("/global/health", http.StatusOK) // /healthz não existe no agente de conversa
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusOK {
		t.Fatalf("agente de conversa pronto = %d %s", rr.Code, rr.Body)
	}
	if got := up.probed(); len(got) != 1 || got[0] != "/global/health" {
		t.Fatalf("caminho sondado = %v", got)
	}
	up.set("/global/health", http.StatusFound) // redirecionamento conta como de pé, sem seguir
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusOK {
		t.Fatalf("redirecionamento = %d", rr.Code)
	}
	up.set("/global/health", http.StatusInternalServerError)
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("erro do agente = %d", rr.Code)
	}
}

func TestReadyHasTheSameAccessRulesAsTheEditor(t *testing.T) {
	e, up := newReadyEnv(t)
	up.set("/healthz", http.StatusOK)

	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "workspace.not_running") {
		t.Fatalf("em pausa = %d %s", rr.Code, rr.Body)
	}
	_ = e.apps.SetWorkspaceRuntime(e.ctx, e.ws.ID, apps.StateRunning, "c", "n")
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "workspace.not_open") {
		t.Fatalf("sem bloqueio = %d %s", rr.Code, rr.Body)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if rr := e.do(e.joao, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "workspace.in_use") {
		t.Fatalf("outra pessoa da área = %d %s", rr.Code, rr.Body)
	}
	if rr := e.do(e.out, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("fora da área = %d", rr.Code)
	}
	if rr := e.do(nil, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("sem sessão = %d", rr.Code)
	}
	if rr := e.do(e.maria, "POST", "/w/orcamento/_ready", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d", rr.Code)
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusOK {
		t.Fatalf("quem detém o bloqueio = %d %s", rr.Code, rr.Body)
	}
}

func TestReadyFallsBackToTheCodeServerPathWithoutRecipes(t *testing.T) {
	e, up := newReadyEnv(t)
	e.px.Recipes = nil
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	up.set("/healthz", http.StatusOK)
	if rr := e.do(e.maria, "GET", "/w/orcamento/_ready", ""); rr.Code != http.StatusOK {
		t.Fatalf("sem repositório de Receitas = %d", rr.Code)
	}
}
