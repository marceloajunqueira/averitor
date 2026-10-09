package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/providers/publisher/coolify"
)

type fakeCoolify struct {
	mu          sync.Mutex
	token       string
	projects    []map[string]string
	apps        []map[string]any
	keys        []map[string]string
	creates     map[string]int
	failOnce    map[string]bool
	deployments []map[string]string
	lastDomains any
	nextID      int
}

func newFakeCoolify(token string) (*fakeCoolify, *httptest.Server) {
	f := &fakeCoolify{token: token, creates: map[string]int{}, failOnce: map[string]bool{}}
	return f, httptest.NewServer(f)
}

func (f *fakeCoolify) uuid() string { f.nextID++; return fmt.Sprintf("uuid-%d", f.nextID) }

func (f *fakeCoolify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writeJSON(w, 401, map[string]string{"message": "Unauthenticated."})
		return
	}
	for k := range f.failOnce {
		if strings.HasPrefix(r.Method+" "+r.URL.Path, k) {
			delete(f.failOnce, k)
			writeJSON(w, 503, map[string]string{})
			return
		}
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case p == "/projects" && r.Method == "GET":
		writeJSON(w, 200, f.projects)
	case p == "/projects" && r.Method == "POST":
		f.creates["project"]++
		pr := map[string]string{"uuid": f.uuid(), "name": body["name"].(string)}
		f.projects = append(f.projects, pr)
		writeJSON(w, 201, pr)
	case p == "/servers":
		writeJSON(w, 200, []map[string]string{{"uuid": "srv-1", "name": "localhost"}})
	case p == "/security/keys" && r.Method == "GET":
		writeJSON(w, 200, f.keys)
	case p == "/security/keys" && r.Method == "POST":
		f.creates["key"]++
		k := map[string]string{"uuid": f.uuid(), "name": body["name"].(string)}
		f.keys = append(f.keys, k)
		writeJSON(w, 201, k)
	case p == "/applications" && r.Method == "GET":
		writeJSON(w, 200, f.apps)
	case p == "/applications/private-deploy-key" && r.Method == "POST":
		f.creates["app"]++
		if repo, _ := body["git_repository"].(string); !strings.HasPrefix(repo, "git@") && !strings.HasPrefix(repo, "https://") && !strings.HasPrefix(repo, "http://") && !strings.HasPrefix(repo, "git://") {
			writeJSON(w, 422, map[string]any{"message": "Validation failed.", "errors": map[string][]string{"git_repository": {"formato inválido"}}})
			return
		}
		for _, need := range []string{"project_uuid", "server_uuid", "private_key_uuid", "git_repository", "git_branch", "build_pack"} {
			if body[need] == nil || body[need] == "" {
				writeJSON(w, 422, map[string]string{"message": need + " ausente"})
				return
			}
		}
		a := map[string]any{"uuid": f.uuid(), "name": body["name"], "repo": body["git_repository"], "instant": body["instant_deploy"], "build_pack": body["build_pack"]}
		f.apps = append(f.apps, a)
		writeJSON(w, 201, a)
	case strings.HasPrefix(p, "/applications/") && r.Method == "PATCH":
		f.lastDomains = body["docker_compose_domains"]
		writeJSON(w, 200, map[string]string{})
	case strings.HasPrefix(p, "/applications/") && r.Method == "DELETE":
		id := strings.TrimPrefix(p, "/applications/")
		var kept []map[string]any
		found := false
		for _, a := range f.apps {
			if a["uuid"] == id {
				found = true
				continue
			}
			kept = append(kept, a)
		}
		f.apps = kept
		if !found {
			writeJSON(w, 404, map[string]string{})
			return
		}
		writeJSON(w, 200, map[string]string{"message": "deleted"})
	case strings.HasPrefix(p, "/deployments/applications/"):
		writeJSON(w, 200, map[string]any{"count": len(f.deployments), "deployments": f.deployments})
	default:
		writeJSON(w, 404, map[string]string{"message": "rota não simulada: " + r.Method + " " + p})
	}
}

func coolifyAdapter(t *testing.T, url, token string) providers.Publisher {
	t.Helper()
	p, err := coolify.New(providers.Config{Name: "c", BaseURL: url, Token: token, Raw: json.RawMessage(`{"serverUuid":""}`)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func publish(ctx context.Context, p providers.Publisher) (providers.RemoteApp, error) {
	proj, err := p.EnsureProject(ctx, providers.AreaRef{Name: "Financeiro", Slug: "financeiro"})
	if err != nil {
		return providers.RemoteApp{}, err
	}
	app, err := p.EnsureApp(ctx, providers.PublishSpec{
		Project: proj, Name: "financeiro-orcamento", Branch: "main", InstantDeploy: true,
		Repo:       providers.RemoteRepo{SSHURL: "ssh://git@gitea.test/financeiro/orcamento.git"},
		ReadKeyPEM: "-----BEGIN OPENSSH PRIVATE KEY-----\nx\n-----END OPENSSH PRIVATE KEY-----\n", ReadKeyTitle: "craftero-orcamento",
	})
	if err != nil {
		return app, err
	}
	return app, p.SetDomain(ctx, app, "orcamento.apps.acme.com")
}

func TestCoolifyProjectPerAreaAppNamedAreaDashApp(t *testing.T) {
	f, srv := newFakeCoolify("tok")
	defer srv.Close()
	p := coolifyAdapter(t, srv.URL, "tok")
	ctx := context.Background()

	app, err := publish(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if app.Name != "financeiro-orcamento" || app.UUID == "" {
		t.Fatalf("app = %+v", app)
	}
	if len(f.projects) != 1 || f.projects[0]["name"] != "financeiro" {
		t.Fatalf("um projeto por área: %v", f.projects)
	}
	if f.apps[0]["build_pack"] != "dockercompose" || f.apps[0]["instant"] != true {
		t.Fatalf("app deve ser compose com primeiro deploy: %v", f.apps[0])
	}
	domains, _ := json.Marshal(f.lastDomains)
	if !strings.Contains(string(domains), "https://orcamento.apps.acme.com") {
		t.Fatalf("domínio = %s", domains)
	}

	// outro app da mesma área reutiliza o projeto
	proj, _ := p.EnsureProject(ctx, providers.AreaRef{Name: "Financeiro", Slug: "financeiro"})
	if proj.UUID != f.projects[0]["uuid"] || f.creates["project"] != 1 {
		t.Fatal("o projeto da área deve ser reutilizado")
	}
}

func TestCoolifyRepeatDoesNotDuplicate(t *testing.T) {
	f, srv := newFakeCoolify("tok")
	defer srv.Close()
	p := coolifyAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	first, err := publish(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	second, err := publish(ctx, p)
	if err != nil || second.UUID != first.UUID {
		t.Fatalf("repetir: %+v %v", second, err)
	}
	if f.creates["project"] != 1 || f.creates["app"] != 1 || f.creates["key"] != 1 {
		t.Fatalf("duplicou: %v", f.creates)
	}
}

func TestCoolifyResumesAfterFailure(t *testing.T) {
	f, srv := newFakeCoolify("tok")
	defer srv.Close()
	p := coolifyAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	f.failOnce["POST /api/v1/applications/private-deploy-key"] = true
	if _, err := publish(ctx, p); providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("falha = %v", err)
	}
	if f.creates["project"] != 1 || f.creates["key"] != 1 || f.creates["app"] != 0 {
		t.Fatalf("estado após a falha: %v", f.creates)
	}
	if _, err := publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if f.creates["project"] != 1 || f.creates["key"] != 1 || f.creates["app"] != 1 {
		t.Fatalf("retomada: %v", f.creates)
	}
}

func TestCoolifyDeployHookAndLatestDeployment(t *testing.T) {
	f, srv := newFakeCoolify("tok")
	defer srv.Close()
	p := coolifyAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	app, _ := publish(ctx, p)

	url, auth, err := p.DeployHookURL(ctx, app)
	if err != nil || !strings.HasPrefix(url, srv.URL+"/api/v1/deploy?uuid="+app.UUID) || auth.Name != "Authorization" || auth.Value != "Bearer tok" {
		t.Fatalf("hook = %q %+v %v", url, auth, err)
	}
	if st, _ := p.LatestDeployment(ctx, app); st.State != "none" {
		t.Fatalf("sem deploys = %+v", st)
	}
	for status, want := range map[string]string{"queued": "queued", "in_progress": "running", "finished": "success", "failed": "failed"} {
		f.deployments = []map[string]string{{"status": status}}
		if st, err := p.LatestDeployment(ctx, app); err != nil || st.State != want {
			t.Errorf("status %s => %+v %v, quer %s", status, st, err, want)
		}
	}
	f.deployments = []map[string]string{{"status": "finished"}}
	if st, _ := p.LatestDeployment(ctx, app); !st.Final() {
		t.Fatal("success é estado final")
	}
}

func TestCoolifyInvalidCredentialsUnreachableAndDelete(t *testing.T) {
	f, srv := newFakeCoolify("tok")
	ctx := context.Background()
	if err := coolifyAdapter(t, srv.URL, "errado").Test(ctx); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("token errado = %v", err)
	}
	p := coolifyAdapter(t, srv.URL, "tok")
	if err := p.Test(ctx); err != nil {
		t.Fatal(err)
	}
	app, _ := publish(ctx, p)
	for i := 0; i < 2; i++ {
		if err := p.DeleteApp(ctx, app); err != nil {
			t.Fatalf("delete #%d: %v", i, err)
		}
	}
	if len(f.apps) != 0 {
		t.Fatal("app não removido")
	}
	srv.Close()
	if err := p.Test(ctx); providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("fora do ar = %v", err)
	}
}
