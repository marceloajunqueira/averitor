package wshosts

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Cancel interrompe a movimentação do tenant: na fila, só a descarta; em andamento, cancela a cópia (a origem fica intacta e o que já foi
// gravado no destino é removido). Depois da troca de servidor não há o que cancelar.
func (s *TenantMoveService) Cancel(ctx context.Context, tenantID string) error {
	mv, err := s.Latest(ctx, tenantID)
	if err != nil {
		return err
	}
	if !mv.Active() {
		return &MoveRefusedError{Reason: "no_active_move"}
	}
	if mv.State == TMQueued {
		res, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'canceled', error = 'cancelado', finished_at = ? WHERE id = ? AND state = 'queued'`, s.now(), mv.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			_, _ = s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_move_apps SET state = 'canceled' WHERE move_id = ?`, mv.ID)
			return nil
		}
		// o worker pegou a movimentação agora: segue como em andamento
	}
	s.mu.Lock()
	cancel, busy := s.cancels[tenantID], s.busy
	if cancel == nil && busy { // o worker acabou de pegar a movimentação: ele cancela assim que registrar o contexto
		if s.cancelReq == nil {
			s.cancelReq = map[string]bool{}
		}
		s.cancelReq[tenantID] = true
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel(errCanceled)
		return nil
	}
	if busy {
		return nil
	}
	return s.Recover(ctx) // a central reiniciou no meio e nenhum worker corre: só o registro precisa ser corrigido
}

var errCanceled = errors.New("cancelado")

// ConfirmCleanup apaga, nos servidores de origem, as cópias antigas (pasta e backups) do tenant depois da troca e leva a movimentação a
// "done". Cada app só é apagado se ainda vive no destino (MoveService.cleanOld).
func (s *TenantMoveService) ConfirmCleanup(ctx context.Context, tenantID string) error {
	var id string
	err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT id FROM tenant_moves WHERE tenant_id = ? AND state = 'awaiting_cleanup' ORDER BY queued_at DESC, rowid DESC LIMIT 1`, tenantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return &MoveRefusedError{Reason: "no_cleanup_pending"}
	}
	if err != nil {
		return err
	}
	if s.Moves == nil {
		return errors.New("limpeza indisponível")
	}
	pending, err := s.pendingOld(ctx, id)
	if err != nil {
		return err
	}
	for _, mv := range pending {
		if err := s.Moves.cleanOld(ctx, mv); err != nil {
			return err
		}
	}
	_, err = s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'done' WHERE id = ? AND state = 'awaiting_cleanup'`, id)
	return err
}

func (s *TenantMoveService) pendingOld(ctx context.Context, moveID string) ([]*MoveView, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT `+moveCols+` FROM host_moves WHERE tenant_move_id = ? AND state = 'awaiting_cleanup'`, moveID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*MoveView
	for rows.Next() {
		v, err := scanMove(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// CleanupPending, na remoção do tenant, apaga as cópias antigas que ainda esperam confirmação e encerra os registros: sem isso os
// dados de um tenant apagado ficariam para sempre no servidor de origem.
func (s *TenantMoveService) CleanupPending(ctx context.Context, tenantID string) error {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT id FROM tenant_moves WHERE tenant_id = ? AND state = 'awaiting_cleanup'`, tenantID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, id := range ids {
		if s.Moves != nil {
			pending, err := s.pendingOld(ctx, id)
			if err != nil {
				return err
			}
			for _, mv := range pending {
				if err := s.Moves.cleanOld(ctx, mv, true); err != nil {
					return err
				}
			}
		}
		if _, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'done' WHERE id = ?`, id); err != nil {
			return err
		}
	}
	_, err = s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'canceled', error = 'tenant removido', finished_at = ? WHERE tenant_id = ? AND state = 'queued'`, s.now(), tenantID)
	return err
}

// Recover, ao subir a central, encerra como "failed" as movimentações que a reinicialização interrompeu, remove do destino o que elas
// tinham gravado (a origem nunca foi tocada) e encerra a manutenção. As da fila continuam na fila.
func (s *TenantMoveService) Recover(ctx context.Context) error {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT id, tenant_id, to_host FROM tenant_moves WHERE state IN ('stopping', 'copying')`)
	if err != nil {
		return err
	}
	type item struct{ id, tenant, to string }
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.tenant, &it.to) == nil {
			list = append(list, it)
		}
	}
	_ = rows.Close()
	now := s.now()
	for _, it := range list {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		s.cleanDestination(cctx, it.id, it.to, AppCopied, AppCopying)
		cancel()
		if _, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_move_apps SET state = 'failed' WHERE move_id = ? AND state IN ('pending', 'copying', 'copied')`, it.id); err != nil {
			return err
		}
		if _, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'failed', error = 'interrompido', finished_at = ? WHERE id = ?`, now, it.id); err != nil {
			return err
		}
		if _, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET state = 'placed', updated_at = ? WHERE tenant_id = ? AND state = 'moving'`, now, it.tenant); err != nil {
			return err
		}
	}
	return nil
}

// Reassign troca o servidor de um tenant cujo servidor foi dado como perdido: não há cópia (os dados se foram); as colocações antigas
// são esquecidas e os ambientes são recriados vazios no novo servidor, a partir do código no repositório, quando forem ligados.
func (s *TenantMoveService) Reassign(ctx context.Context, tenantID, toHost string) error {
	from, _, err := s.tenantRow(ctx, tenantID)
	if err != nil {
		return err
	}
	cur, err := s.Store.Get(ctx, from)
	if err != nil {
		return err
	}
	if cur.State != StateLost {
		return &MoveRefusedError{Reason: "source_not_lost"}
	}
	to, err := s.Store.Get(ctx, toHost)
	if err != nil {
		return err
	}
	if !eligible(to) {
		return &MoveRefusedError{Reason: "dest_state"}
	}
	var open int
	if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE tenant_id = ? AND state IN ('queued', 'stopping', 'copying')`, tenantID).Scan(&open); err != nil {
		return err
	}
	if open > 0 {
		return &MoveRefusedError{Reason: "active_move"}
	}
	tx, err := s.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_placements WHERE tenant_id = ? AND host_id = ?`, tenantID, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tenants SET host_id = ? WHERE id = ?`, toHost, tenantID); err != nil {
		return err
	}
	return tx.Commit()
}
