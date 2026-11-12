package coolify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/providers"
)

func newTestAdapter(t *testing.T, srv *httptest.Server) *Adapter {
	t.Helper()
	p, err := New(providers.Config{Name: "coolify", BaseURL: srv.URL, Token: "tok", Raw: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	a := p.(*Adapter)
	a.domainWait, a.domainPoll = 500*time.Millisecond, 5*time.Millisecond
	return a
}

func TestSetDomainWaitsForCoolifyToLoadTheComposeFileThenRedeploys(t *testing.T) {
	var patches, deploys atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch:
			if patches.Add(1) < 3 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"Validation failed.","errors":{"docker_compose_domains":"Cannot set docker_compose_domains without docker_compose_raw."}}`))
				return
			}
			_, _ = w.Write([]byte(`{"uuid":"abc"}`))
		case r.URL.Path == "/api/v1/deploy":
			deploys.Add(1)
			_, _ = w.Write([]byte(`{"deployments":[]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/deployments/applications/"):
			_, _ = w.Write([]byte(`{"deployments":[{"status":"in_progress"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := newTestAdapter(t, srv)
	if err := a.SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "orcamento.apps.acme.com"); err != nil {
		t.Fatal(err)
	}
	if patches.Load() != 3 || deploys.Load() != 1 {
		t.Fatalf("PATCH = %d, publicações = %d", patches.Load(), deploys.Load())
	}
}

func TestSetDomainGivesUpWithAHintWhenTheComposeFileNeverLoads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	a := newTestAdapter(t, srv)
	a.domainWait = 30 * time.Millisecond
	err := a.SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "x.apps.acme.com")
	if err == nil || providers.CodeOf(err) != providers.CodeConflict || !strings.Contains(err.Error(), "Reload Compose File") {
		t.Fatalf("erro = %v", err)
	}
}

func TestSetDomainDoesNotRetryOtherFailures(t *testing.T) {
	var patches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		patches.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	a := newTestAdapter(t, srv)
	if err := a.SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "x.apps.acme.com"); err == nil || patches.Load() != 1 {
		t.Fatalf("erro = %v, PATCH = %d", err, patches.Load())
	}
}

func TestAFailedDeploymentStopsTheWaitAndShowsItsRealCause(t *testing.T) {
	var patches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch:
			patches.Add(1)
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/deployments/applications/"):
			_, _ = w.Write([]byte(`{"deployments":[{"status":"failed","finished_at":"2026-01-01T10:00:00Z","logs":"[{\"output\":\"Container app Starting\",\"hidden\":false},{\"output\":\"Bind for 0.0.0.0:8501 failed: port is already allocated\",\"hidden\":false},{\"output\":\"segredo\",\"hidden\":true}]"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := newTestAdapter(t, srv)
	a.domainWait = 10 * time.Second
	err := a.SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "x.apps.acme.com")
	if err == nil || !strings.Contains(err.Error(), "port is already allocated") || strings.Contains(err.Error(), "segredo") {
		t.Fatalf("erro = %v", err)
	}
	if patches.Load() != 1 {
		t.Fatalf("não devia insistir depois da falha: %d tentativas", patches.Load())
	}
}

func TestLatestDeploymentExplainsAFailureWithTheLogTail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deployments":[{"status":"failed","logs":"[{\"output\":\"erro: Bind for 0.0.0.0:8501 failed\"}]"}]}`))
	}))
	defer srv.Close()
	st, err := newTestAdapter(t, srv).LatestDeployment(context.Background(), providers.RemoteApp{UUID: "abc"})
	if err != nil || st.State != "failed" || !strings.Contains(st.Message, "Bind for 0.0.0.0:8501 failed") {
		t.Fatalf("status = %+v %v", st, err)
	}
}

func TestEnsureAppRemovesTheLeftoverOfADeletedAveritorAppAndKeepsItsOwn(t *testing.T) {
	var deleted []string
	var created atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/applications":
			_, _ = w.Write([]byte(`[{"uuid":"velho","name":"fin-orcamento","description":"Criado pelo Averitor (averitor-app:APP-ANTIGO)"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers":
			_, _ = w.Write([]byte(`[{"uuid":"srv1","name":"localhost"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/security/keys":
			_, _ = w.Write([]byte(`[{"uuid":"key1","name":"averitor-orcamento-novo12345"}]`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/applications/"):
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/applications/"))
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/applications/private-deploy-key":
			created.Add(1)
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if d, _ := in["description"].(string); !strings.Contains(d, "averitor-app=APP-NOVO") || strings.Contains(d, ":") {
				t.Errorf("descrição sem a marca do app: %q", d)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"uuid":"novo"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := newTestAdapter(t, srv)
	app, err := a.EnsureApp(context.Background(), providers.PublishSpec{Name: "fin-orcamento", AppID: "APP-NOVO", ReadKeyTitle: "averitor-orcamento-novo12345"})
	if err != nil || app.UUID != "novo" || len(deleted) != 1 || deleted[0] != "velho"+"?delete_configurations=true&delete_volumes=true&docker_cleanup=true" && deleted[0] != "velho" {
		t.Fatalf("app = %+v, err = %v, removidos = %v", app, err, deleted)
	}
	if created.Load() != 1 {
		t.Fatalf("deveria recriar: %d", created.Load())
	}
}

func TestEnsureAppReusesItsOwnAppOnRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/applications" {
			_, _ = w.Write([]byte(`[{"uuid":"meu","name":"fin-orcamento","description":"Criado pelo Averitor (averitor-app=APP-NOVO)"}]`))
			return
		}
		t.Errorf("não devia chamar %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	app, err := newTestAdapter(t, srv).EnsureApp(context.Background(), providers.PublishSpec{Name: "fin-orcamento", AppID: "APP-NOVO"})
	if err != nil || app.UUID != "meu" {
		t.Fatalf("app = %+v %v", app, err)
	}
}

func TestSetDomainHintsAtAStaleAccessKeyWhenCoolifyCannotReadTheRepository(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_, _ = w.Write([]byte(`{"deployments":[{"status":"failed","logs":"[{\"output\":\"ERROR: Repository not found.\"}]"}]}`))
	}))
	defer srv.Close()
	err := newTestAdapter(t, srv).SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "x.apps.acme.com")
	if err == nil || !strings.Contains(err.Error(), "chave de acesso antiga") {
		t.Fatalf("erro = %v", err)
	}
}

func TestSetDomainShowsTheCauseAtTheEndOfALongLogAndHintsAtAnEmptyRepository(t *testing.T) {
	key := "LS0tLS1CRUdJTiBPUEVOU1NIIFBSSVZBVEUgS0VZLS0tLS0K" + strings.Repeat("QUJD", 600)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		out := "Deployment failed: Command execution failed (exit code 128): docker exec c bash -c 'echo '" + key + "' | base64 -d' | fatal: Remote branch main not found in upstream origin"
		logs, _ := json.Marshal([]map[string]any{{"output": out, "hidden": false}})
		body, _ := json.Marshal(map[string]any{"deployments": []map[string]any{{"status": "failed", "logs": string(logs)}}})
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	err := newTestAdapter(t, srv).SetDomain(context.Background(), providers.RemoteApp{UUID: "abc"}, "x.apps.acme.com")
	if err == nil || strings.Contains(err.Error(), "LS0tLS1CRUdJTi") || !strings.Contains(err.Error(), "Remote branch main not found") || !strings.Contains(err.Error(), "o repositório está vazio") {
		t.Fatalf("erro = %v", err)
	}
}

func TestMarkerOfReadsBothTheCurrentAndTheLegacyFormat(t *testing.T) {
	for in, want := range map[string]string{
		"Criado pelo Averitor (averitor-app=ABC)": "ABC",
		"Criado pelo Averitor (averitor-app:ABC)": "ABC",
		"app criado à mão":                        "",
	} {
		if got := markerOf(in); got != want {
			t.Errorf("markerOf(%q) = %q, esperava %q", in, got, want)
		}
	}
}

func TestDescriptionTextKeepsOnlyWhatCoolifyAccepts(t *testing.T) {
	for in, want := range map[string]string{
		"Área Dev":                "Área Dev",
		"Área Vendas: B2B #1":     "Área Vendas B2B 1",
		"Criado (averitor-app=X)": "Criado (averitor-app=X)",
	} {
		if got := descriptionText(in); got != want {
			t.Errorf("descriptionText(%q) = %q, esperava %q", in, got, want)
		}
	}
}
