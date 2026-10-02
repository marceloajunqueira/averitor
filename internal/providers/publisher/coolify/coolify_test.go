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

	"github.com/craftero/craftero/internal/providers"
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
