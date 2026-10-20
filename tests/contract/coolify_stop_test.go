package contract

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/averitor/averitor/internal/providers"
)

// fakeCoolifyLifecycle imita parar e iniciar um app: o estado só muda se for diferente (repetir não tem efeito).
type fakeCoolifyLifecycle struct {
	mu      sync.Mutex
	running bool
	changes int
	// postOnly imita o Coolify que só aceita POST; sem ele, só GET (versões antigas).
	postOnly, getOnly bool
	down              bool
}

func (f *fakeCoolifyLifecycle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		writeJSON(w, 503, map[string]string{})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok" {
		writeJSON(w, 401, map[string]string{})
		return
	}
	if (f.postOnly && r.Method != "POST") || (f.getOnly && r.Method != "GET") {
		writeJSON(w, 405, map[string]string{})
		return
	}
	switch {
	case r.URL.Path == "/api/v1/applications/app-1/stop":
		if f.running {
			f.running, f.changes = false, f.changes+1
		}
	case r.URL.Path == "/api/v1/applications/app-1/start":
		if !f.running {
			f.running, f.changes = true, f.changes+1
		}
	default:
		writeJSON(w, 404, map[string]string{})
		return
	}
	writeJSON(w, 200, map[string]string{"message": "ok"})
}

func TestCoolifyStopAndStartAreIdempotent(t *testing.T) {
	for name, f := range map[string]*fakeCoolifyLifecycle{
		"post": {running: true, postOnly: true}, "get": {running: true, getOnly: true},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(f)
			defer srv.Close()
			pub := coolifyAdapter(t, srv.URL, "tok")
			ctx := context.Background()
			if !pub.Capabilities().Stop {
				t.Fatal("o Coolify deve declarar a capacidade Stop")
			}
			for i := 0; i < 2; i++ {
				if err := pub.Stop(ctx, mgmtApp); err != nil {
					t.Fatal(err)
				}
			}
			if f.running || f.changes != 1 {
				t.Errorf("parar duas vezes: running=%v changes=%d", f.running, f.changes)
			}
			for i := 0; i < 2; i++ {
				if err := pub.Start(ctx, mgmtApp); err != nil {
					t.Fatal(err)
				}
			}
			if !f.running || f.changes != 2 {
				t.Errorf("iniciar duas vezes: running=%v changes=%d", f.running, f.changes)
			}
		})
	}
}

func TestCoolifyStopUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	err := coolifyAdapter(t, url, "tok").Stop(context.Background(), mgmtApp)
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.Code != providers.CodeUnreachable {
		t.Fatalf("destino fora do ar = %v", err)
	}
}

func TestCoolifyStopWithoutEndpointReportsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 404, map[string]string{}) }))
	defer srv.Close()
	err := coolifyAdapter(t, srv.URL, "tok").Stop(context.Background(), mgmtApp)
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.Code != providers.CodeNotFound || !strings.Contains(pe.Error(), "stop") {
		t.Fatalf("sem endpoint = %v", err)
	}
}
