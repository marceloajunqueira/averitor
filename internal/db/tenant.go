package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
)

// ErrNoTenant é devolvido quando uma consulta ao banco de tenant chega sem tenant no contexto: nenhum código consegue ler o
// banco errado por esquecimento (FR-028).
var ErrNoTenant = errors.New("db: contexto sem tenant")

type tenantKey struct{}

// WithTenant devolve um contexto que roteia o banco para o tenant id. O orgctx.With chama esta função.
func WithTenant(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, tenantKey{}, id)
}

// TenantFrom devolve o tenant do contexto.
func TenantFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(tenantKey{}).(string)
	return id, ok && id != ""
}

// failConnector faz toda abertura de conexão falhar com err; serve para devolver *sql.Row e *sql.Rows com o erro certo.
type failConnector struct{ err error }

func (f failConnector) Connect(context.Context) (driver.Conn, error) { return nil, f.err }
func (f failConnector) Driver() driver.Driver                        { return failDriver{f.err} }

type failDriver struct{ err error }

func (f failDriver) Open(string) (driver.Conn, error) { return nil, f.err }

// failDB devolve um *sql.DB cujas chamadas todas falham com err.
func failDB(err error) *sql.DB { return sql.OpenDB(failConnector{err}) }
