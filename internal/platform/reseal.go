package platform

import (
	"context"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/secrets"
)

// ResealResult resume a reselagem de um tenant.
type ResealResult struct {
	Resealed   int // valores regravados com a chave do tenant
	Unreadable int // valores que nenhuma chave abre (cifrados por outra instalação); ficam como estão
}

// ResealTenant regrava com a chave do tenant todo valor cifrado que ainda só abre com a chave mestra pura (instalações
// anteriores à spec 004). É idempotente e segura com o app em uso: cada linha é atualizada só se o valor não mudou desde a
// leitura. Roda com o contexto do tenant.
func ResealTenant(ctx context.Context, d *db.DB, kr *secrets.Keyring, tenantID string) (ResealResult, error) {
	var res ResealResult
	ctx = orgctx.With(ctx, tenantID)
	sealer := kr.Tenant(tenantID, false)
	for _, col := range secrets.Inventory {
		if err := resealColumn(ctx, d, kr, sealer, tenantID, col, &res); err != nil {
			return res, fmt.Errorf("%s.%s: %w", col.Table, col.Column, err)
		}
	}
	return res, nil
}

type resealRow struct {
	keys []any
	val  []byte
}

func resealColumn(ctx context.Context, d *db.DB, kr *secrets.Keyring, sealer secrets.Sealer, tenantID string, col secrets.Column, res *ResealResult) error {
	q := fmt.Sprintf(`SELECT %s, %s FROM %s WHERE %s IS NOT NULL`, strings.Join(col.Keys, ", "), col.Column, col.Table, col.Column)
	rows, err := d.Read.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	var todo []resealRow
	for rows.Next() {
		keys := make([]any, len(col.Keys))
		dest := make([]any, 0, len(keys)+1)
		for i := range keys {
			dest = append(dest, &keys[i])
		}
		var val []byte
		dest = append(dest, &val)
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return err
		}
		if len(val) == 0 {
			continue
		}
		if kr.NeedsReseal(ctx, tenantID, val) {
			todo = append(todo, resealRow{keys: keys, val: val})
		} else if _, err := sealer.Open(ctx, val); err != nil {
			res.Unreadable++
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	where := make([]string, len(col.Keys))
	for i, k := range col.Keys {
		where[i] = k + " = ?"
	}
	upd := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s AND %s = ?`, col.Table, col.Column, strings.Join(where, " AND "), col.Column)
	legacy := kr.Tenant(tenantID, true)
	for _, r := range todo {
		plain, err := legacy.Open(ctx, r.val)
		if err != nil {
			res.Unreadable++
			continue
		}
		fresh, err := sealer.Seal(ctx, plain)
		if err != nil {
			return err
		}
		args := append([]any{fresh}, r.keys...)
		args = append(args, r.val)
		if _, err := d.Write.ExecContext(ctx, upd, args...); err != nil {
			return err
		}
		res.Resealed++
	}
	return nil
}

// ResealLegacy é a tarefa `reselar-segredos`: percorre os tenants que ainda têm segredos cifrados com a chave mestra pura,
// regrava-os e, quando nada fica por regravar, limpa a marca do tenant.
func (r *Runtime) ResealLegacy(ctx context.Context) error {
	rows, err := r.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE legacy_keys = 1 AND state IN ('active', 'suspended')`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		res, err := ResealTenant(ctx, r.DB, r.Keyring, id)
		if err != nil {
			return fmt.Errorf("reselar os segredos do tenant %s: %w", id, err)
		}
		if res.Unreadable == 0 {
			if err := r.ClearLegacyKeys(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}
