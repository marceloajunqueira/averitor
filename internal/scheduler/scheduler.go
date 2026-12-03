// Package scheduler roda as tarefas periódicas do Averitor em um único tick de processo
// (TTL, carência, métricas, retenção), sem serviços externos.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/orgctx"
)

// Job é uma tarefa periódica; uma execução só começa quando a anterior terminou.
type Job struct {
	Name  string
	Every time.Duration
	// Timeout substitui JobTimeout nos jobs longos (por exemplo, o backup diário).
	Timeout time.Duration
	Run     func(ctx context.Context) error
	// Aligned faz o job disparar na virada de cada período de Every (no relógio, em UTC), e não Every depois do último disparo.
	Aligned bool
}

// JobTimeout limita cada execução: uma chamada travada (por exemplo, ao Docker) não pode segurar o job para sempre.
const JobTimeout = 5 * time.Minute

type entry struct {
	job       Job
	last      time.Time
	running   bool
	perTenant bool
	tenant    string // preenchido nas entradas por tenant
}

// dueAt diz se já passou o período do job desde o último disparo (ou, nos alinhados, se virou o período no relógio).
func (e *entry) dueAt(now time.Time) bool {
	if e.job.Aligned && e.job.Every > 0 {
		return now.UTC().Truncate(e.job.Every).After(e.last.UTC().Truncate(e.job.Every))
	}
	return now.Sub(e.last) >= e.job.Every
}

// Recorder guarda o resultado de cada execução de uma tarefa por tenant (platform.db, job_runs).
type Recorder interface {
	Record(ctx context.Context, tenantID, job string, started time.Time, took time.Duration, err error)
}

// Scheduler dispara os jobs vencidos a cada tick.
type Scheduler struct {
	tick time.Duration
	now  func() time.Time
	log  *slog.Logger

	mu       sync.Mutex
	entries  []*entry
	byTenant map[string]*entry // por tarefa e tenant: a lentidão de um tenant só atrasa a própria tarefa dele
	tenants  func(ctx context.Context) []string
	rec      Recorder
	wg       sync.WaitGroup
}

// New cria o agendador; tick de 15 s em produção.
func New(tick time.Duration, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.Default()
	}
	return &Scheduler{tick: tick, now: time.Now, log: log, byTenant: map[string]*entry{}}
}

// SetTenants define quem lista os tenants ativos para as tarefas por tenant; sem isso, elas rodam uma vez, sem tenant.
func (s *Scheduler) SetTenants(f func(ctx context.Context) []string) {
	s.mu.Lock()
	s.tenants = f
	s.mu.Unlock()
}

// SetRecorder define onde gravar o resultado das tarefas por tenant.
func (s *Scheduler) SetRecorder(r Recorder) {
	s.mu.Lock()
	s.rec = r
	s.mu.Unlock()
}

// RegisterPerTenant adiciona uma tarefa que roda uma vez por tenant ativo, com o contexto dele (orgctx.With). Cada tenant tem
// o próprio relógio e a própria trava de execução: a falha, o pânico ou a lentidão em um tenant (que acaba no timeout) não
// atrasa a tarefa dos outros (FR-044).
func (s *Scheduler) RegisterPerTenant(name string, every, timeout time.Duration, run func(ctx context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, &entry{job: Job{Name: name, Every: every, Timeout: timeout, Run: run}, perTenant: true})
}

// Register adiciona um job; o primeiro disparo ocorre no primeiro tick.
func (s *Scheduler) Register(name string, every time.Duration, run func(ctx context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, &entry{job: Job{Name: name, Every: every, Run: run}})
}

// Align faz os jobs com esses nomes dispararem na virada do período (a cada hora cheia, para Every de 1 h): o backup das 03h
// começa às 03h, e não no primeiro tick depois delas contado a partir da subida do processo.
func (s *Scheduler) Align(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		for _, n := range names {
			if e.job.Name == n {
				e.job.Aligned = true
			}
		}
	}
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
	tenants, rec := s.tenants, s.rec
	entries := append([]*entry(nil), s.entries...)
	s.mu.Unlock()

	// os tenants são consultados fora do lock: a consulta toca o banco da plataforma
	var ids []string
	for _, e := range entries {
		if e.perTenant {
			if tenants != nil {
				ids = tenants(ctx)
			} else {
				ids = []string{""}
			}
			break
		}
	}

	s.mu.Lock()
	var due []*entry
	consider := func(e *entry) {
		if !e.running && (e.last.IsZero() || e.dueAt(now)) {
			e.running = true
			e.last = now
			due = append(due, e)
		}
	}
	for _, e := range entries {
		if !e.perTenant {
			consider(e)
			continue
		}
		for _, id := range ids {
			key := e.job.Name + "\x00" + id
			te, ok := s.byTenant[key]
			if !ok {
				te = &entry{job: e.job, perTenant: true, tenant: id}
				s.byTenant[key] = te
			}
			consider(te)
		}
	}
	s.mu.Unlock()

	for _, e := range due {
		s.wg.Add(1)
		go func(e *entry) {
			defer s.wg.Done()
			started := s.now()
			var runErr error
			defer func() {
				if r := recover(); r != nil {
					runErr = fmt.Errorf("pânico: %v", r)
					s.log.Error("job do agendador falhou com pânico", "job", e.job.Name, "tenant", e.tenant, "panic", r)
				}
				if e.perTenant && rec != nil && e.tenant != "" {
					rec.Record(context.WithoutCancel(ctx), e.tenant, e.job.Name, started, s.now().Sub(started), runErr)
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
			if e.tenant != "" {
				jobCtx = orgctx.With(jobCtx, e.tenant)
			}
			if runErr = e.job.Run(jobCtx); runErr != nil && ctx.Err() == nil {
				s.log.Error("job do agendador falhou", "job", e.job.Name, "tenant", e.tenant, "err", runErr)
			}
		}(e)
	}
}
