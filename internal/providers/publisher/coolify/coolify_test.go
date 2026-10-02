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
		case strings.HasPrefix(r.URL.Path, "/api/v1/deploy"):
			deploys.Add(1)
			_, _ = w.Write([]byte(`{"deployments":[]}`))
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
