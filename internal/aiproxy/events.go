package aiproxy

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
)

// Event é uma chamada ao modelo, pronta para gravar.
type Event struct {
	TenantID   string
	At         time.Time
	AppID      string
	UserID     string // quem detinha o editor na hora; vazio se ninguém
	KeyID      string
	Model      string
	Path       string
	Usage      Usage
	CostMicros int64
	Streamed   bool
	Status     int
	LatencyMs  int64
	Err        string // trecho do erro do provedor, sem segredos
	// Para diagnosticar limites do provedor: o que o pedido pedia e o que a resposta disse sobre os limites.
	RequestBytes int64
	MaxTokens    int64
	Messages     int
	Tools        int
	Concurrent   int
	Limits       string
}

// Recorder grava os eventos em lote, fora do caminho da chamada: um evento nunca atrasa a resposta ao ambiente.
type Recorder struct {
	DB         *db.DB
	Log        *slog.Logger
	FlushEvery time.Duration // padrão 2 s
	Buffer     int           // eventos pendentes antes de descartar (padrão 4096)

	once    sync.Once
	ch      chan Event
	done    chan struct{}
	dropped atomic.Int64
}

func (r *Recorder) init() {
	r.once.Do(func() {
		n := r.Buffer
		if n <= 0 {
			n = 4096
		}
		r.ch, r.done = make(chan Event, n), make(chan struct{})
	})
}

// Run grava até o contexto terminar e então esvazia o que sobrou.
func (r *Recorder) Run(ctx context.Context) {
	r.init()
	every := r.FlushEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	defer close(r.done)
	var batch []Event
	flush := func(c context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := r.write(c, batch); err != nil && r.Log != nil {
			r.Log.Warn("não foi possível gravar o consumo de IA", "eventos", len(batch), "err", err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case ev := <-r.ch:
			batch = append(batch, ev)
			if len(batch) >= 200 {
				flush(ctx)
			}
		case <-t.C:
			flush(ctx)
		case <-ctx.Done():
			for {
				select {
				case ev := <-r.ch:
					batch = append(batch, ev)
				default:
					flush(context.WithoutCancel(ctx))
					return
				}
			}
		}
	}
}

// Wait espera Run terminar (depois de cancelar o contexto dele).
func (r *Recorder) Wait() {
	r.init()
	<-r.done
}

// Record enfileira o evento; com a fila cheia ele é descartado (e contado), porque medir não pode travar o ambiente.
func (r *Recorder) Record(ev Event) {
	r.init()
	select {
	case r.ch <- ev:
	default:
		if n := r.dropped.Add(1); n%100 == 1 && r.Log != nil {
			r.Log.Warn("consumo de IA descartado: a fila de gravação está cheia", "descartados", n)
		}
	}
}

// Dropped diz quantos eventos foram descartados desde o início.
func (r *Recorder) Dropped() int64 { return r.dropped.Load() }

func (r *Recorder) write(ctx context.Context, batch []Event) error {
	byTenant := map[string][]Event{}
	for _, ev := range batch {
		byTenant[ev.TenantID] = append(byTenant[ev.TenantID], ev)
	}
	var first error
	for tenant, evs := range byTenant {
		tctx := orgctx.With(ctx, tenant)
		tx, err := r.DB.Write.BeginTx(tctx, nil)
		if err != nil {
			first = firstErr(first, err)
			continue
		}
		for _, ev := range evs {
			at := ev.At
			if at.IsZero() {
				at = time.Now()
			}
			var user any
			if ev.UserID != "" {
				user = ev.UserID
			}
			_, err := tx.ExecContext(tctx,
				`INSERT INTO ai_usage_events (id, at, app_id, user_id, ai_key_id, model, path, tokens_in, tokens_out, tokens_cached, cost_micros, estimated, streamed, status, latency_ms, error,
				 request_bytes, max_tokens, messages, tools, concurrent, limits)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				db.NewID(), at.UTC().Format(time.RFC3339Nano), ev.AppID, user, ev.KeyID, ev.Model, ev.Path, ev.Usage.In, ev.Usage.Out, ev.Usage.Cached,
				ev.CostMicros, b2i(ev.Usage.Estimated), b2i(ev.Streamed), ev.Status, ev.LatencyMs, ev.Err,
				ev.RequestBytes, ev.MaxTokens, ev.Messages, ev.Tools, ev.Concurrent, ev.Limits)
			if err != nil {
				first = firstErr(first, err)
				break
			}
		}
		if err := tx.Commit(); err != nil {
			first = firstErr(first, err)
		}
	}
	return first
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Purge apaga os eventos anteriores a before do tenant (retenção) e devolve quantos eram.
func Purge(ctx context.Context, d *db.DB, tenantID string, before time.Time) (int64, error) {
	res, err := d.Write.ExecContext(orgctx.With(ctx, tenantID), `DELETE FROM ai_usage_events WHERE at < ?`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
