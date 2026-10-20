package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// tenantIDPattern limita o id usado como nome de pasta: nada de separadores nem de "..".
var tenantIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// PoolOptions configura o conjunto de bancos de tenant.
type PoolOptions struct {
	// MaxOpen é o máximo de tenants abertos ao mesmo tempo (padrão 16); passa disso só enquanto os mais antigos estiverem em uso.
	MaxOpen int
	// IdleTimeout fecha o tenant sem uso há esse tempo (padrão 5 min).
	IdleTimeout time.Duration
	// Grace é o tempo mínimo desde o último uso antes de poder fechar um tenant (padrão 2 s).
	Grace time.Duration
	// DB ajusta o tamanho dos bancos abertos (conexões de leitura e cache).
	DB Options
	// Migrations e MigrationsDir dizem de onde vêm as migrações do esquema do tenant (padrão: as embutidas deste pacote).
	Migrations    fs.FS
	MigrationsDir string
	Now           func() time.Time
	OnOpenFailed  func(tenantID string, err error)
}

// Pool abre sob demanda o banco de cada tenant em <root>/tenants/<id>/tenant.db, no máximo MaxOpen ao mesmo tempo.
type Pool struct {
	root string
	opt  PoolOptions

	mu      sync.Mutex
	entries map[string]*entry
	closed  bool
}

type entry struct {
	db       *DB
	lastUsed time.Time
	opening  chan struct{} // fechado quando a abertura termina
	err      error
}

// NewPool cria o conjunto; root é o diretório de dados (DATA_DIR).
func NewPool(root string, opt PoolOptions) *Pool {
	if opt.MaxOpen <= 0 {
		opt.MaxOpen = 16
	}
	if opt.IdleTimeout <= 0 {
		opt.IdleTimeout = 5 * time.Minute
	}
	if opt.Grace < 0 {
		opt.Grace = 0
	} else if opt.Grace == 0 {
		opt.Grace = 2 * time.Second
	}
	if opt.DB.ReadConns == 0 {
		opt.DB.ReadConns = 2
	}
	if opt.DB.ReadCacheKB == 0 {
		opt.DB.ReadCacheKB = 2048
	}
	return &Pool{root: root, opt: opt, entries: map[string]*entry{}}
}

func (p *Pool) now() time.Time {
	if p.opt.Now != nil {
		return p.opt.Now()
	}
	return time.Now()
}

// Path devolve o arquivo do banco de um tenant.
func (p *Pool) Path(tenantID string) string {
	return filepath.Join(p.root, "tenants", tenantID, "tenant.db")
}

// DB devolve o banco roteado: cada chamada usa o tenant do contexto (db.WithTenant ou orgctx.With) e falha sem ele.
func (p *Pool) DB() *DB { return p.DBFor("") }

// DBFor é o DB roteado com um tenant padrão para as chamadas sem tenant no contexto: é o que a instalação standalone usa,
// para o código que não carrega o contexto continuar funcionando como com o banco único. Um tenant no contexto vence.
func (p *Pool) DBFor(defaultTenant string) *DB {
	return &DB{Read: routed{p, false, defaultTenant}, Write: routed{p, true, defaultTenant}}
}

// With roda fn com o contexto do tenant id; o banco abre (e migra) se ainda não estiver aberto.
func (p *Pool) With(ctx context.Context, tenantID string, fn func(ctx context.Context) error) error {
	ctx = WithTenant(ctx, tenantID)
	if _, err := p.open(ctx, tenantID); err != nil {
		return err
	}
	return fn(ctx)
}

// Migrate abre o banco do tenant (criando a pasta) e aplica as migrações pendentes.
func (p *Pool) Migrate(ctx context.Context, tenantID string) error {
	_, err := p.open(ctx, tenantID)
	return err
}

// MigrateAll migra os tenants ids, no máximo parallel de cada vez, e devolve o erro de cada um que falhou; a falha de um não
// impede os outros (FR-029).
func (p *Pool) MigrateAll(ctx context.Context, ids []string, parallel int) map[string]error {
	if parallel <= 0 {
		parallel = 4
	}
	var mu sync.Mutex
	out := map[string]error{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)
	for _, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := p.Migrate(ctx, id); err != nil {
				mu.Lock()
				out[id] = err
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

// OpenCount devolve quantos tenants estão abertos agora.
func (p *Pool) OpenCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.entries {
		if e.db != nil {
			n++
		}
	}
	return n
}

// Forget fecha e esquece o tenant (usado ao remover ou restaurar o arquivo); espera as consultas em andamento.
func (p *Pool) Forget(tenantID string) {
	p.mu.Lock()
	e := p.entries[tenantID]
	delete(p.entries, tenantID)
	p.mu.Unlock()
	if e != nil && e.db != nil {
		_ = e.db.Close()
	}
}

// Close fecha todos os bancos abertos.
func (p *Pool) Close() error {
	p.mu.Lock()
	p.closed = true
	es := p.entries
	p.entries = map[string]*entry{}
	p.mu.Unlock()
	var first error
	for _, e := range es {
		<-e.openingOrClosed()
		if e.db != nil {
			if err := e.db.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func (e *entry) openingOrClosed() <-chan struct{} {
	if e.opening == nil {
		c := make(chan struct{})
		close(c)
		return c
	}
	return e.opening
}

// open devolve o banco do tenant, abrindo-o se preciso; chamadas simultâneas ao mesmo tenant abrem uma vez só.
func (p *Pool) open(ctx context.Context, tenantID string) (*DB, error) {
	if !tenantIDPattern.MatchString(tenantID) {
		return nil, fmt.Errorf("db: id de tenant inválido %q", tenantID)
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, sql.ErrConnDone
	}
	if e, ok := p.entries[tenantID]; ok {
		e.lastUsed = p.now()
		ch := e.opening
		p.mu.Unlock()
		if ch != nil {
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		p.mu.Lock()
		cur, still := p.entries[tenantID]
		p.mu.Unlock()
		if !still || cur != e {
			return p.open(ctx, tenantID)
		}
		return e.db, e.err
	}
	e := &entry{opening: make(chan struct{}), lastUsed: p.now()}
	p.entries[tenantID] = e
	toClose := p.evictLocked(tenantID)
	p.mu.Unlock()
	for _, d := range toClose {
		_ = d.Close()
	}

	d, err := p.openFile(ctx, tenantID)

	p.mu.Lock()
	e.db, e.err = d, err
	if err != nil && p.entries[tenantID] == e {
		delete(p.entries, tenantID)
	}
	close(e.opening)
	e.opening = nil
	p.mu.Unlock()
	if err != nil && p.opt.OnOpenFailed != nil {
		p.opt.OnOpenFailed(tenantID, err)
	}
	return d, err
}

func (p *Pool) migrationSource() (fs.FS, string) {
	if p.opt.Migrations != nil {
		return p.opt.Migrations, p.opt.MigrationsDir
	}
	return migrationsFS, "migrations"
}

func (p *Pool) openFile(ctx context.Context, tenantID string) (*DB, error) {
	file := p.Path(tenantID)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return nil, err
	}
	fsys, dir := p.migrationSource()
	d, err := OpenFS(ctx, file, fsys, dir, p.opt.DB)
	if err != nil {
		return nil, fmt.Errorf("abrir banco do tenant %s: %w", tenantID, err)
	}
	return d, nil
}

// evictLocked escolhe os bancos a fechar quando passa de MaxOpen ou há tenant ocioso demais: só fecha os que não estão em uso
// e não foram tocados há pelo menos Grace; devolve-os para fechar fora do lock.
func (p *Pool) evictLocked(keep string) []*DB {
	type cand struct {
		id string
		e  *entry
	}
	now := p.now()
	var open []cand
	for id, e := range p.entries {
		if e.db != nil && id != keep {
			open = append(open, cand{id, e})
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].e.lastUsed.Before(open[j].e.lastUsed) })
	idle := func(c cand) bool {
		if now.Sub(c.e.lastUsed) < p.opt.Grace {
			return false
		}
		return c.e.db.Read.Stats().InUse == 0 && c.e.db.Write.Stats().InUse == 0
	}
	var out []*DB
	total := len(open) + 1
	for _, c := range open {
		timedOut := now.Sub(c.e.lastUsed) >= p.opt.IdleTimeout
		if (total > p.opt.MaxOpen || timedOut) && idle(c) {
			delete(p.entries, c.id)
			out = append(out, c.e.db)
			total--
		}
	}
	return out
}

// Sweep fecha os tenants ociosos há mais de IdleTimeout; chamada periódica do agendador.
func (p *Pool) Sweep() {
	p.mu.Lock()
	toClose := p.evictLocked("")
	p.mu.Unlock()
	for _, d := range toClose {
		_ = d.Close()
	}
}
