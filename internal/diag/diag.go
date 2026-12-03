// Package diag registra a saúde do próprio processo: se o Averitor trava, o registro mostra se foi o banco, o Docker
// ou nada dentro dele (linhas continuam saindo, então o problema está fora do processo).
package diag

import (
	"context"
	"database/sql"
	"log/slog"
	"runtime"
	"time"
)

// Probe é uma checagem com nome (por exemplo, "banco-leitura").
type Probe struct {
	Name string
	Run  func(ctx context.Context) error
}

// Options ajusta o intervalo e os limites (os padrões servem à produção).
type Options struct {
	Every    time.Duration // cadência das checagens (padrão 15 s)
	Slow     time.Duration // acima disso a checagem vira aviso (padrão 1 s)
	Timeout  time.Duration // checagem que passa disso é dada como travada (padrão 5 s)
	Summary  time.Duration // cadência do resumo de saúde (padrão 30 min; problemas saem na hora, como aviso)
	DBs      map[string]interface{ Stats() sql.DBStats }
	Probes   []Probe
	Overview func() map[string]any
}

// Watch checa em segundo plano até ctx terminar. Cada checagem roda em goroutine própria, então uma travada não
// atrasa as outras nem este laço.
func Watch(ctx context.Context, log *slog.Logger, o Options) {
	if o.Every <= 0 {
		o.Every = 15 * time.Second
	}
	if o.Slow <= 0 {
		o.Slow = time.Second
	}
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Summary <= 0 {
		o.Summary = 30 * time.Minute
	}
	tick := time.NewTicker(o.Every)
	defer tick.Stop()
	lastSummary := time.Now()
	stuck := map[string]bool{}
	results := make(chan result, len(o.Probes))
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-results:
			delete(stuck, r.name)
		case <-tick.C:
			for _, p := range o.Probes {
				if stuck[p.Name] {
					log.Warn("checagem de saúde ainda travada", "check", p.Name)
					continue
				}
				stuck[p.Name] = true
				go run(ctx, log, p, o, results)
			}
			if time.Since(lastSummary) >= o.Summary {
				lastSummary = time.Now()
				log.Info("saúde do Averitor", summary(o)...)
			}
		}
	}
}

type result struct{ name string }

func run(ctx context.Context, log *slog.Logger, p Probe, o Options, out chan<- result) {
	cctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	began := time.Now()
	err := p.Run(cctx)
	took := time.Since(began)
	switch {
	case err != nil:
		log.Warn("checagem de saúde falhou", "check", p.Name, "took_ms", took.Milliseconds(), "err", err)
	case took >= o.Slow:
		log.Warn("checagem de saúde lenta", append([]any{"check", p.Name, "took_ms", took.Milliseconds()}, summary(o)...)...)
	}
	out <- result{p.Name}
}

func summary(o Options) []any {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	out := []any{"goroutines", runtime.NumGoroutine(), "heap_mb", m.HeapAlloc >> 20, "sys_mb", m.Sys >> 20}
	for name, db := range o.DBs {
		s := db.Stats()
		out = append(out, name+"_em_uso", s.InUse, name+"_esperas", s.WaitCount, name+"_espera_ms", s.WaitDuration.Milliseconds())
	}
	if o.Overview != nil {
		for k, v := range o.Overview() {
			out = append(out, k, v)
		}
	}
	return out
}
