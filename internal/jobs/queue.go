// Package jobs é a fila dos processos pesados (provisionar, ligar e desligar ambientes): cada classe tem um limite de
// execuções ao mesmo tempo, e o excedente espera em ordem de chegada.
package jobs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/orgctx"
)

// ErrCanceled é o resultado de um pedido cancelado enquanto esperava na fila.
var ErrCanceled = errors.New("pedido cancelado")

// Classes de trabalho.
const (
	ClassProvision = "provision"
	ClassStart     = "start"
	ClassStop      = "stop"
	ClassDelete    = "delete" // exclusão de app (publicação, repositório e pasta de dados)
)

// State é a situação de um trabalho.
type State string

const (
	StateQueued  State = "queued"
	StateRunning State = "running"
	StateDone    State = "done"
	StateFailed  State = "failed"
)

// Info descreve um trabalho: Position é 1 para o próximo da fila e 0 quando já executa ou terminou.
type Info struct {
	State    State
	Position int
	Err      error
}

// ClassStats resume uma classe.
type ClassStats struct {
	Class   string `json:"class"`
	Limit   int    `json:"limit"`
	Running int    `json:"running"`
	Queued  int    `json:"queued"`
}

type job struct {
	tenant string // vazio nos pedidos sem tenant (testes e tarefas da plataforma)
	class  string
	key    string
	fn     func(ctx context.Context) error
	done   chan struct{}
	err    error
}

type class struct {
	limit   int
	running int
	waiting []*job
}

type finished struct {
	err error
	at  time.Time
}

// Queue executa trabalhos com limite por classe. Antes de Start os trabalhos só esperam.
type Queue struct {
	// Limits define o limite de cada classe; classe ausente ou sem valor positivo usa DefaultLimit.
	Limits       map[string]int
	DefaultLimit int
	// Keep é por quanto tempo o resultado de um trabalho concluído fica consultável (padrão 10 min).
	Keep time.Duration
	// Timeout limita cada trabalho; Timeouts define o limite de uma classe (sem valor, vale Timeout; zero = sem limite).
	Timeout  time.Duration
	Timeouts map[string]time.Duration
	Now      func() time.Time

	mu       sync.Mutex
	ctx      context.Context
	classes  map[string]*class
	active   map[string]*job // por classe+chave: na fila ou executando
	finished map[string]finished
}

func (q *Queue) now() time.Time {
	if q.Now != nil {
		return q.Now()
	}
	return time.Now()
}

func (q *Queue) init() {
	if q.classes == nil {
		q.classes = map[string]*class{}
		q.active = map[string]*job{}
		q.finished = map[string]finished{}
	}
}

func (q *Queue) class(name string) *class {
	c, ok := q.classes[name]
	if !ok {
		c = &class{}
		q.classes[name] = c
	}
	c.limit = q.Limits[name]
	if c.limit <= 0 {
		c.limit = q.DefaultLimit
	}
	if c.limit <= 0 {
		c.limit = 1
	}
	return c
}

func id(class, key string) string { return class + "\x00" + key }

// Start libera a execução: ctx é o contexto dos trabalhos (terminar o ctx interrompe os que estão rodando).
func (q *Queue) Start(ctx context.Context) {
	q.mu.Lock()
	q.init()
	q.ctx = ctx
	for name := range q.classes {
		q.dispatch(name)
	}
	q.mu.Unlock()
}

// Submit enfileira o trabalho. Se já há um da mesma classe e chave na fila ou executando, não enfileira outro e
// devolve false. O tenant do pedido é o do contexto de quem chama pelo SubmitCtx; Submit enfileira sem tenant.
func (q *Queue) Submit(className, key string, fn func(ctx context.Context) error) bool {
	return q.SubmitFor("", className, key, fn)
}

// SubmitFor enfileira o trabalho em nome do tenant; o trabalho roda com o contexto desse tenant (banco e segredos).
func (q *Queue) SubmitFor(tenantID, className, key string, fn func(ctx context.Context) error) bool {
	_, added := q.submit(tenantID, className, key, fn)
	return added
}

// SubmitCtx enfileira o trabalho em nome do tenant do contexto.
func (q *Queue) SubmitCtx(ctx context.Context, className, key string, fn func(ctx context.Context) error) bool {
	return q.SubmitFor(tenantOf(ctx), className, key, fn)
}

func tenantOf(ctx context.Context) string {
	id, _ := orgctx.ID(ctx)
	return id
}

func (q *Queue) submit(tenantID, className, key string, fn func(ctx context.Context) error) (*job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	if j, ok := q.active[id(className, key)]; ok {
		return j, false
	}
	j := &job{tenant: tenantID, class: className, key: key, fn: fn, done: make(chan struct{})}
	q.active[id(className, key)] = j
	delete(q.finished, id(className, key))
	c := q.class(className)
	c.waiting = append(c.waiting, j)
	q.dispatch(className)
	return j, true
}

// Do enfileira e espera o resultado (ou ctx terminar, caso em que o trabalho continua na fila). O tenant é o do contexto.
func (q *Queue) Do(ctx context.Context, className, key string, fn func(ctx context.Context) error) error {
	j, _ := q.submit(tenantOf(ctx), className, key, fn)
	select {
	case <-j.done:
		return j.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CancelQueued cancela um pedido que ainda espera na fila (um que já executa não é interrompido); devolve se cancelou.
// Com tenantID não vazio, só cancela se o pedido for desse tenant.
func (q *Queue) CancelQueued(tenantID, className, key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	j, ok := q.active[id(className, key)]
	if !ok || (tenantID != "" && j.tenant != tenantID) {
		return false
	}
	return q.cancelWaiting(j)
}

// CancelTenant cancela todos os pedidos que esperam na fila do tenant e devolve quantos eram; os que já executam seguem.
func (q *Queue) CancelTenant(tenantID string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	var victims []*job
	for _, c := range q.classes {
		for _, w := range c.waiting {
			if w.tenant == tenantID {
				victims = append(victims, w)
			}
		}
	}
	n := 0
	for _, j := range victims {
		if q.cancelWaiting(j) {
			n++
		}
	}
	return n
}

// cancelWaiting tira j da lista de espera e conclui o pedido com ErrCanceled; quem chama segura q.mu.
func (q *Queue) cancelWaiting(j *job) bool {
	c := q.class(j.class)
	for i, w := range c.waiting {
		if w != j {
			continue
		}
		c.waiting = append(c.waiting[:i:i], c.waiting[i+1:]...)
		j.err = ErrCanceled
		delete(q.active, id(j.class, j.key))
		q.finished[id(j.class, j.key)] = finished{err: ErrCanceled, at: q.now()}
		close(j.done)
		return true
	}
	return false
}

// dispatch inicia os trabalhos que cabem no limite; quem chama segura q.mu.
func (q *Queue) dispatch(name string) {
	if q.ctx == nil {
		return
	}
	c := q.class(name)
	for c.running < c.limit && len(c.waiting) > 0 {
		j := c.waiting[0]
		c.waiting = c.waiting[1:]
		c.running++
		go q.run(c, j)
	}
}

func (q *Queue) run(c *class, j *job) {
	ctx := q.ctx
	if j.tenant != "" {
		ctx = orgctx.With(ctx, j.tenant)
	}
	var cancel context.CancelFunc = func() {}
	limit := q.Timeout
	if t, ok := q.Timeouts[j.class]; ok {
		limit = t
	}
	if limit > 0 {
		ctx, cancel = context.WithTimeout(ctx, limit)
	}
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = errors.New("pânico no trabalho")
			}
		}()
		return j.fn(ctx)
	}()
	cancel()

	q.mu.Lock()
	j.err = err
	c.running--
	delete(q.active, id(j.class, j.key))
	q.finished[id(j.class, j.key)] = finished{err: err, at: q.now()}
	q.forget()
	q.dispatch(j.class)
	q.mu.Unlock()
	close(j.done)
}

// forget descarta resultados antigos; quem chama segura q.mu.
func (q *Queue) forget() {
	keep := q.Keep
	if keep <= 0 {
		keep = 10 * time.Minute
	}
	for k, f := range q.finished {
		if q.now().Sub(f.at) > keep {
			delete(q.finished, k)
		}
	}
}

// Info devolve a situação do trabalho; ok é falso quando ele é desconhecido (nunca existiu ou o resultado expirou).
func (q *Queue) Info(className, key string) (Info, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	if j, ok := q.active[id(className, key)]; ok {
		for i, w := range q.class(className).waiting {
			if w == j {
				return Info{State: StateQueued, Position: i + 1}, true
			}
		}
		return Info{State: StateRunning}, true
	}
	if f, ok := q.finished[id(className, key)]; ok {
		if f.err != nil {
			return Info{State: StateFailed, Err: f.err}, true
		}
		return Info{State: StateDone}, true
	}
	return Info{}, false
}

// JobInfo descreve um pedido na fila ou em execução, para a central.
type JobInfo struct {
	TenantID string `json:"tenantId"`
	Class    string `json:"class"`
	Key      string `json:"key"`
	State    State  `json:"state"`
	Position int    `json:"position"` // 1 = o próximo da fila; 0 quando já executa
}

// Snapshot é a fila inteira num instante.
type Snapshot struct {
	Classes []ClassStats `json:"classes"`
	Jobs    []JobInfo    `json:"jobs"`
}

// Snapshot devolve as classes e todos os pedidos em espera ou em execução, com o tenant de cada um: os que esperam por
// classe e posição, depois os que executam.
func (q *Queue) Snapshot() Snapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	s := Snapshot{Classes: []ClassStats{}, Jobs: []JobInfo{}}
	waiting := map[*job]bool{}
	for _, name := range []string{ClassProvision, ClassStart, ClassStop, ClassDelete} {
		c := q.class(name)
		s.Classes = append(s.Classes, ClassStats{Class: name, Limit: c.limit, Running: c.running, Queued: len(c.waiting)})
		for i, w := range c.waiting {
			waiting[w] = true
			s.Jobs = append(s.Jobs, JobInfo{TenantID: w.tenant, Class: w.class, Key: w.key, State: StateQueued, Position: i + 1})
		}
	}
	for _, j := range q.active {
		if !waiting[j] {
			s.Jobs = append(s.Jobs, JobInfo{TenantID: j.tenant, Class: j.class, Key: j.key, State: StateRunning})
		}
	}
	return s
}

// Stats resume cada classe conhecida, em ordem estável.
func (q *Queue) Stats() []ClassStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.init()
	out := []ClassStats{}
	for _, name := range []string{ClassProvision, ClassStart, ClassStop, ClassDelete} {
		c := q.class(name)
		out = append(out, ClassStats{Class: name, Limit: c.limit, Running: c.running, Queued: len(c.waiting)})
	}
	return out
}

// Activity é o que um app tem na fila ou em execução: Kind é a classe (provision, start ou stop), e Position é a vez
// na fila (1 = o próximo) quando ainda espera.
type Activity struct {
	Kind     string `json:"kind"`
	Queued   bool   `json:"queued"`
	Position int    `json:"position,omitempty"`
}

// ActivityOf devolve o trabalho em andamento do app, ou nil. Todas as classes usam o id do app como chave.
func (q *Queue) ActivityOf(appID string) *Activity {
	for _, kind := range []string{ClassProvision, ClassStart, ClassStop, ClassDelete} {
		if info, ok := q.Info(kind, appID); ok && (info.State == StateQueued || info.State == StateRunning) {
			return &Activity{Kind: kind, Queued: info.State == StateQueued, Position: info.Position}
		}
	}
	return nil
}
