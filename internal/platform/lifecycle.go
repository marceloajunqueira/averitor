package platform

import (
	"context"
	"github.com/averitor/averitor/internal/orgctx"
	"time"
)

// Suspend bloqueia o tenant: o estado muda na hora (portal, API e gateway passam a barrar) e depois a fila é cancelada, os
// ambientes são desligados e os apps parados no destino. Se o destino estiver fora do ar, o bloqueio já vale e a parada é
// repetida por ReconcileApps até confirmar.
func (t *Tenants) Suspend(ctx context.Context, actor, id, reason string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State != StateActive {
		return ErrStateInvalid
	}
	if err := t.guard(ctx, id); err != nil {
		return err
	}
	now := t.now().UTC().Format(time.RFC3339Nano)
	res, err := t.Plat.Write.ExecContext(ctx,
		`UPDATE tenants SET state = 'suspended', suspend_reason = ?, suspended_at = ?, apps_stopped = 0 WHERE id = ? AND state = 'active'`, reason, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStateInvalid
	}
	t.reload(ctx)
	t.record(ctx, actor, "tenant.suspend", id, reason, nil)
	if t.Hooks.Suspend != nil {
		if err := t.Hooks.Suspend(orgctx.With(ctx, id), id); err != nil {
			t.log().Warn("falha ao desligar a fila e os ambientes do tenant suspenso", "tenant", id, "err", err)
		}
	}
	t.stopApps(ctx, id)
	return nil
}

func (t *Tenants) stopApps(ctx context.Context, id string) {
	if t.Hooks.StopApps == nil {
		_, _ = t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET apps_stopped = 1 WHERE id = ? AND state = 'suspended'`, id)
		return
	}
	if err := t.Hooks.StopApps(orgctx.With(ctx, id), id); err != nil {
		t.log().Warn("não foi possível parar os apps no destino; será repetido", "tenant", id, "err", err)
		return
	}
	_, _ = t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET apps_stopped = 1 WHERE id = ? AND state = 'suspended'`, id)
}

// Reactivate volta o tenant a ativo e religa os apps no destino. Os ambientes de edição não são religados: cada pessoa
// liga o seu quando precisar.
func (t *Tenants) Reactivate(ctx context.Context, actor, id string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State != StateSuspended {
		return ErrStateInvalid
	}
	res, err := t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET state = 'active', suspend_reason = '', suspended_at = NULL WHERE id = ? AND state = 'suspended'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStateInvalid
	}
	t.reload(ctx)
	t.record(ctx, actor, "tenant.reactivate", id, "", nil)
	t.startApps(ctx, id)
	return nil
}

// startApps religa os apps de um tenant ativo que ainda estão marcados como parados.
func (t *Tenants) startApps(ctx context.Context, id string) {
	if t.Hooks.StartApps != nil {
		if err := t.Hooks.StartApps(orgctx.With(ctx, id), id); err != nil {
			t.log().Warn("não foi possível religar os apps no destino; será repetido", "tenant", id, "err", err)
			return
		}
	}
	_, _ = t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET apps_stopped = 0 WHERE id = ? AND state = 'active'`, id)
}

// ReconcileApps é a tarefa global "suspensao-apps": repete a parada dos apps dos tenants suspensos e o religamento dos
// reativados até o destino confirmar. Devolve quantos tenants ainda estão pendentes.
func (t *Tenants) ReconcileApps(ctx context.Context) (pending int, err error) {
	rows, err := t.Plat.Read.QueryContext(ctx, `SELECT id, state FROM tenants WHERE apps_stopped = (CASE state WHEN 'suspended' THEN 0 WHEN 'active' THEN 1 ELSE -1 END)`)
	if err != nil {
		return 0, err
	}
	type item struct{ id, state string }
	var todo []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.state) == nil {
			todo = append(todo, it)
		}
	}
	rows.Close()
	for _, it := range todo {
		if it.state == StateSuspended {
			t.stopApps(ctx, it.id)
		} else {
			t.startApps(ctx, it.id)
		}
		var stopped int
		_ = t.Plat.Read.QueryRowContext(ctx, `SELECT apps_stopped FROM tenants WHERE id = ?`, it.id).Scan(&stopped)
		if (it.state == StateSuspended && stopped == 0) || (it.state == StateActive && stopped == 1) {
			pending++
		}
	}
	return pending, nil
}
