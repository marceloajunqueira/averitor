package db

import (
	"context"
	"database/sql"
)

// routed é a Conn do Pool: cada chamada escolhe o banco do tenant do contexto; sem tenant no contexto usa def (instalação
// standalone, onde há um só tenant e o código que não passa o contexto continua funcionando), ou falha se def for vazio.
type routed struct {
	p     *Pool
	write bool
	def   string
}

var noTenant = failDB(ErrNoTenant)

func (r routed) pick(ctx context.Context) (Conn, error) {
	id, ok := TenantFrom(ctx)
	if !ok {
		id = r.def
	}
	if id == "" {
		return nil, ErrNoTenant
	}
	d, err := r.p.open(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.write {
		return d.Write, nil
	}
	return d.Read, nil
}

func (r routed) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	c, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return c.ExecContext(ctx, q, args...)
}

func (r routed) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	c, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return c.QueryContext(ctx, q, args...)
}

func (r routed) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	c, err := r.pick(ctx)
	if err != nil {
		return failDB(err).QueryRowContext(ctx, q, args...)
	}
	return c.QueryRowContext(ctx, q, args...)
}

func (r routed) BeginTx(ctx context.Context, o *sql.TxOptions) (*sql.Tx, error) {
	c, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return c.BeginTx(ctx, o)
}

func (r routed) Conn(ctx context.Context) (*sql.Conn, error) {
	c, err := r.pick(ctx)
	if err != nil {
		return nil, err
	}
	return c.Conn(ctx)
}

// As variantes sem contexto usam o tenant padrão (standalone); sem ele falham com ErrNoTenant.
func (r routed) Exec(q string, args ...any) (sql.Result, error) {
	return r.ExecContext(context.Background(), q, args...)
}
func (r routed) Query(q string, args ...any) (*sql.Rows, error) {
	return r.QueryContext(context.Background(), q, args...)
}
func (r routed) QueryRow(q string, args ...any) *sql.Row {
	return r.QueryRowContext(context.Background(), q, args...)
}

// Stats soma as estatísticas dos bancos de tenant abertos (para o diagnóstico).
func (r routed) Stats() sql.DBStats {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	var s sql.DBStats
	for _, e := range r.p.entries {
		if e.db == nil {
			continue
		}
		var c Conn = e.db.Read
		if r.write {
			c = e.db.Write
		}
		st := c.Stats()
		s.MaxOpenConnections += st.MaxOpenConnections
		s.OpenConnections += st.OpenConnections
		s.InUse += st.InUse
		s.Idle += st.Idle
		s.WaitCount += st.WaitCount
		s.WaitDuration += st.WaitDuration
	}
	return s
}

// Close não faz nada: quem fecha os bancos é o Pool.
func (routed) Close() error { return nil }
