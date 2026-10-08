// Package db abre o SQLite (WAL), aplica as migrações embutidas e expõe uma conexão de escrita única.
package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB separa escrita (uma conexão, que serializa as gravações) de leitura (várias conexões).
type DB struct {
	Write *sql.DB
	Read  *sql.DB
}

// Open abre o banco em path e aplica as migrações pendentes.
func Open(ctx context.Context, path string) (*DB, error) {
	dsn := func(extra string) string {
		return fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)%s", path, extra)
	}
	w, err := sql.Open("sqlite", dsn(""))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	r, err := sql.Open("sqlite", dsn("&_pragma=cache_size(-4096)"))
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(4)

	d := &DB{Write: w, Read: r}
	if err := d.Migrate(ctx); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

// Close fecha as duas conexões.
func (d *DB) Close() error {
	e1 := d.Read.Close()
	e2 := d.Write.Close()
	if e1 != nil {
		return e1
	}
	return e2
}

// Migrate aplica, em ordem, as migrações ainda não registradas em schema_migrations.
func (d *DB) Migrate(ctx context.Context) error {
	if _, err := d.Write.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		var exists int
		if err := d.Write.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if err := d.apply(ctx, name, string(body)); err != nil {
			return err
		}
	}
	return nil
}

// foreignKeysOff marca a migração que recria tabelas referenciadas por outras: as chaves estrangeiras ficam desligadas
// durante a troca e são conferidas antes do commit (procedimento de 12 passos da documentação do SQLite).
const foreignKeysOff = "-- migrate:foreign-keys-off"

func (d *DB) apply(ctx context.Context, name, body string) error {
	conn, err := d.Write.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	off := strings.HasPrefix(body, foreignKeysOff)
	if off {
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`) }()
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("migração %s: %w", name, err)
	}
	if off {
		var table string
		if err := tx.QueryRowContext(ctx, `SELECT "table" FROM pragma_foreign_key_check LIMIT 1`).Scan(&table); err == nil {
			_ = tx.Rollback()
			return fmt.Errorf("migração %s deixou chaves estrangeiras quebradas em %s", name, table)
		} else if !errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, name, Now()); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// NewID gera um identificador ordenável por tempo (48 bits de milissegundos + 80 bits aleatórios, em hexadecimal).
func NewID() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	if _, err := rand.Read(b[6:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// Now devolve o instante atual em UTC no formato usado no banco.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
