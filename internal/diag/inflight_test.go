package diag

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInflightCountsRunningRequestsAndIgnoresTheEditor(t *testing.T) {
	in := &Inflight{}
	release := make(chan struct{})
	h := in.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	done := make(chan struct{}, 2)
	for _, p := range []string{"/api/v1/apps", "/w/orcamento/"} {
		go func(p string) {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
			done <- struct{}{}
		}(p)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n, _, path := in.Snapshot(); n == 1 && path == "GET /api/v1/apps" {
			close(release)
			<-done
			<-done
			if n, _, _ := in.Snapshot(); n != 0 {
				t.Fatalf("depois de terminar sobraram %d", n)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("a requisição da API não foi contada")
}
