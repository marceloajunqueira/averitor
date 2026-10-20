package tenantexport

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
)

// sourceKeys abre os segredos da origem: com a chave mestra pura (instalação anterior à spec 004) ou com a chave derivada do
// tenant dela (instalação já atualizada). Sem a chave mestra da origem, nenhum segredo abre.
type sourceKeys struct {
	legacy, derived secrets.Sealer
}

func newSourceKeys(master []byte, tenantID string) (*sourceKeys, error) {
	if len(master) == 0 {
		return &sourceKeys{}, nil
	}
	kr, err := secrets.NewKeyring(master)
	if err != nil {
		return nil, fmt.Errorf("chave mestra da origem: %w", err)
	}
	return &sourceKeys{legacy: kr.Tenant(tenantID, true), derived: kr.Tenant(tenantID, false)}, nil
}

// open devolve o texto claro de um valor cifrado pela origem; ok é falso se nenhuma chave abre.
func (k *sourceKeys) open(ctx context.Context, sealed []byte) ([]byte, bool) {
	for _, s := range []secrets.Sealer{k.derived, k.legacy} {
		if s == nil {
			continue
		}
		if plain, err := s.Open(ctx, sealed); err == nil {
			return plain, true
		}
	}
	return nil, false
}

type secretRow struct {
	keys []any
	val  []byte
}

// readSecretColumn lê as linhas com valor numa coluna cifrada.
func readSecretColumn(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, col secrets.Column) ([]secretRow, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`SELECT %s, %s FROM %s WHERE %s IS NOT NULL`, strings.Join(col.Keys, ", "), col.Column, col.Table, col.Column))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []secretRow
	for rows.Next() {
		keys := make([]any, len(col.Keys))
		dest := make([]any, 0, len(keys)+1)
		for i := range keys {
			dest = append(dest, &keys[i])
		}
		var val []byte
		dest = append(dest, &val)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if len(val) > 0 {
			out = append(out, secretRow{keys: keys, val: val})
		}
	}
	return out, rows.Err()
}

func keyString(keys []any) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		switch v := k.(type) {
		case []byte:
			parts[i] = string(v)
		default:
			parts[i] = fmt.Sprint(v)
		}
	}
	return strings.Join(parts, "/")
}

// scanSecrets (DryRun) diz quais segredos da origem abririam e quais não.
func scanSecrets(ctx context.Context, sdb *platformdb.Source, k *sourceKeys, rep *InstallReport) error {
	for _, col := range secrets.Inventory {
		rows, err := readSecretColumn(ctx, sdb, col)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", col.Table, col.Column, err)
		}
		for _, r := range rows {
			if _, ok := k.open(ctx, r.val); ok {
				rep.Resealed++
			} else {
				rep.ResecretNeeded = append(rep.ResecretNeeded, SecretRef{Table: col.Table, Column: col.Column, Key: keyString(r.keys)})
			}
		}
	}
	return nil
}

// reseal abre cada segredo com a chave da origem e o regrava com a chave do novo tenant; o texto claro só existe em memória.
// O que não abre é zerado (NULL, ou vazio onde a coluna não aceita NULL) e vai para a lista de recadastro.
func (im *Importer) reseal(ctx context.Context, tenantID string, k *sourceKeys, rep *InstallReport) error {
	tctx := orgctx.With(ctx, tenantID)
	d := im.Pool.DB()
	sealer := im.Keyring.Tenant(tenantID, false)
	for _, col := range secrets.Inventory {
		rows, err := readSecretColumn(tctx, d.Read, col)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", col.Table, col.Column, err)
		}
		where := make([]string, len(col.Keys))
		for i, key := range col.Keys {
			where[i] = key + " = ?"
		}
		upd := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s AND %s = ?`, col.Table, col.Column, strings.Join(where, " AND "), col.Column)
		for _, r := range rows {
			var fresh any
			if plain, ok := k.open(tctx, r.val); ok {
				sealed, err := sealer.Seal(tctx, plain)
				if err != nil {
					return err
				}
				fresh = sealed
				rep.Resealed++
			} else {
				rep.ResecretNeeded = append(rep.ResecretNeeded, SecretRef{Table: col.Table, Column: col.Column, Key: keyString(r.keys)})
				if col.Nullable {
					fresh = nil
				} else {
					fresh = []byte{}
				}
			}
			args := append([]any{fresh}, r.keys...)
			args = append(args, r.val)
			if _, err := d.Write.ExecContext(tctx, upd, args...); err != nil {
				return err
			}
		}
	}
	return nil
}
