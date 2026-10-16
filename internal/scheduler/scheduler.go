// Package scheduler roda as tarefas periódicas do Averitor em um único tick de processo
// (TTL, carência, métricas, retenção), sem serviços externos.
package scheduler

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Job é uma tarefa periódica; uma execução só começa quando a anterior terminou.
type Job struct {
	Name  string
	Every time.Duration
	// Timeout substitui JobTimeout nos jobs longos (por exemplo, o backup diário).
	Timeout time.Duration
	Run     func(ctx context.Context) error
}

// JobTimeout limita cada execução: uma chamada travada (por exemplo, ao Docker) não pode segurar o job para sempre.
const JobTimeout = 5 * time.Minute

type entry struct {
	job     Job
	last    time.Time
	running bool
}

// Scheduler dispara os jobs vencidos a cada tick.
type Scheduler struct {
	tick time.Duration
	now  func() time.Time
	log  *slog.Logger

	mu      sync.Mutex
	entries []*entry
	wg      sync.WaitGroup
}

// New cria o agendador; tick de 15 s em produção.
func New(tick time.Duration, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.Default()
	}
	return &Scheduler{tick: tick, now: time.Now, log: log}
}

// Register adiciona um job; o primeiro disparo ocorre no primeiro tick.
func (s *Scheduler) Register(name string, every time.Duration, run func(ctx context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, &entry{job: Job{Name: name, Every: every, Run: run}})
}

// RegisterTimeout é o Register para jobs que precisam de mais que JobTimeout.
func (s *Scheduler) RegisterTimeout(name string, every, timeout time.Duration, run func(ctx context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, &entry{job: Job{Name: name, Every: every, Timeout: timeout, Run: run}})
}

// Run bloqueia até ctx terminar e espera os jobs em andamento.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(s.tick)
	defer t.Stop()
	s.fire(ctx)
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
			s.fire(ctx)
		}
	}
}

func (s *Scheduler) fire(ctx context.Context) {
	now := s.now()
	s.mu.Lock()
	var due []*entry
	for _, e := range s.entries {
		if !e.running && (e.last.IsZero() || now.Sub(e.last) >= e.job.Every) {
			e.running = true
			e.last = now
			due = append(due, e)
		}
	}
	s.mu.Unlock()

	for _, e := range due {
		s.wg.Add(1)
		go func(e *entry) {
			defer s.wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.log.Error("job do agendador falhou com pânico", "job", e.job.Name, "panic", r)
				}
				s.mu.Lock()
				e.running = false
				s.mu.Unlock()
			}()
			timeout := JobTimeout
			if e.job.Timeout > 0 {
				timeout = e.job.Timeout
			}
			jobCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			if err := e.job.Run(jobCtx); err != nil && ctx.Err() == nil {
				s.log.Error("job do agendador falhou", "job", e.job.Name, "err", err)
			}
		}(e)
	}
}
