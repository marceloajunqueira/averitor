package diag

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Inflight conta as requisições HTTP em andamento e avisa das lentas. Editor (/w/) e terminal (/t/) duram horas por
// natureza e ficam de fora.
type Inflight struct {
	Log  *slog.Logger
	Slow time.Duration // padrão 10 s

	mu      sync.Mutex
	seq     uint64
	current map[uint64]entry
}

type entry struct {
	method, path string
	at           time.Time
}

func longLived(path string) bool {
	return strings.HasPrefix(path, "/w/") || strings.HasPrefix(path, "/t/")
}

// Wrap devolve next acompanhado pela contagem.
func (i *Inflight) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if longLived(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		i.mu.Lock()
		if i.current == nil {
			i.current = map[uint64]entry{}
		}
		i.seq++
		id := i.seq
		began := time.Now()
		i.current[id] = entry{r.Method, r.URL.Path, began}
		i.mu.Unlock()
		defer func() {
			i.mu.Lock()
			delete(i.current, id)
			i.mu.Unlock()
			slow := i.Slow
			if slow <= 0 {
				slow = 10 * time.Second
			}
			if took := time.Since(began); took >= slow && i.Log != nil {
				i.Log.Warn("requisição lenta", "method", r.Method, "path", r.URL.Path, "took_ms", took.Milliseconds())
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Snapshot devolve quantas requisições estão em andamento e a mais antiga delas.
func (i *Inflight) Snapshot() (n int, oldest time.Duration, path string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := time.Now()
	for _, e := range i.current {
		if d := now.Sub(e.at); d > oldest {
			oldest, path = d, e.method+" "+e.path
		}
	}
	return len(i.current), oldest, path
}
