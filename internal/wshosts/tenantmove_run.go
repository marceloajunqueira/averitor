package wshosts

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// Run é o laço do *worker* único: pega a movimentação mais antiga da fila e a executa, uma de cada vez em toda a central. Bloqueia até
// o contexto acabar; quem o liga deve rodá-lo numa goroutine.
func (s *TenantMoveService) Run(ctx context.Context) {
	for {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wakeCh():
		case <-time.After(5 * time.Second):
		}
	}
}

func (s *TenantMoveService) drain(ctx context.Context) {
	for ctx.Err() == nil {
		s.setBusy(true)
		id := s.claim(ctx)
		if id == "" {
			s.setBusy(false)
			return
		}
		s.process(ctx, id)
		s.setBusy(false)
	}
}

func (s *TenantMoveService) setBusy(b bool) {
	s.mu.Lock()
	s.busy = b
	s.mu.Unlock()
}

// claim passa a próxima movimentação da fila a "stopping" (o índice único recusa se outra já está em andamento).
func (s *TenantMoveService) claim(ctx context.Context) string {
	var id string
	err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT id FROM tenant_moves WHERE state = 'queued' ORDER BY queued_at, rowid LIMIT 1`).Scan(&id)
	if err != nil {
		return ""
	}
	res, err := s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'stopping', started_at = ? WHERE id = ? AND state = 'queued'`, s.now(), id)
	if err != nil {
		return ""
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ""
	}
	return id
}

// progress guarda o andamento da cópia em curso para o progresso e para a vigia de travada.
type progress struct {
	last atomic.Int64 // unix nano do último avanço
	n    atomic.Int64
}

func (p *progress) set(n int64) {
	if p.n.Swap(n) != n {
		p.last.Store(time.Now().UnixNano())
	}
}

func (s *TenantMoveService) process(parent context.Context, id string) {
	mv, err := s.Get(parent, id)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancelCause(parent)
	s.mu.Lock()
	if s.cancels == nil {
		s.cancels = map[string]context.CancelCauseFunc{}
	}
	s.cancels[mv.TenantID] = cancel
	if s.cancelReq[mv.TenantID] { // o cancelamento chegou entre pegar a movimentação e registrar o contexto
		delete(s.cancelReq, mv.TenantID)
		cancel(errCanceled)
	}
	s.mu.Unlock()
	defer func() {
		cancel(nil)
		s.mu.Lock()
		delete(s.cancels, mv.TenantID)
		s.mu.Unlock()
	}()

	// manutenção: as colocações do tenant não aceitam mais nada até o fim
	_, _ = s.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET state = 'moving', updated_at = ? WHERE tenant_id = ? AND state = 'placed'`, s.now(), mv.TenantID)

	if s.Env != nil {
		if err := s.Env.StopTenantEnvs(ctx, mv.TenantID); err != nil {
			s.abort(parent, mv, ctx, "não foi possível desligar os ambientes: "+safeReason(err))
			return
		}
	}
	if err := s.waitStopped(ctx, mv.TenantID); err != nil {
		s.abort(parent, mv, ctx, err.Error())
		return
	}
	if ctx.Err() != nil {
		s.abort(parent, mv, ctx, "cancelado")
		return
	}
	_, _ = s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_moves SET state = 'copying' WHERE id = ?`, id)

	to, err := s.Store.Get(ctx, mv.To)
	if err != nil {
		s.abort(parent, mv, ctx, safeReason(err))
		return
	}
	dstRT, err := s.Router.runtimeOf(to)
	if err != nil {
		s.abort(parent, mv, ctx, safeReason(err))
		return
	}
	dst, ok := dstRT.(Mover)
	if !ok {
		s.abort(parent, mv, ctx, "o servidor de destino não sabe copiar pastas")
		return
	}

	var done int64
	for _, a := range mv.Apps {
		if a.State != AppPending {
			continue
		}
		if ctx.Err() != nil {
			s.abort(parent, mv, ctx, "cancelado")
			return
		}
		res, cerr := s.copyOne(ctx, mv, a, dst, &done)
		if cerr != nil {
			s.abort(parent, mv, ctx, cerr.Error())
			return
		}
		done += res.DataBytes + res.BackupBytes
		_, _ = s.Store.DB.Write.ExecContext(context.WithoutCancel(ctx), `UPDATE tenant_move_apps SET state = 'copied', data_bytes = ?, backup_bytes = ?, files = ? WHERE move_id = ? AND app_id = ?`,
			res.DataBytes, res.BackupBytes, res.Files, id, a.AppID)
		_, _ = s.Store.DB.Write.ExecContext(context.WithoutCancel(ctx), `UPDATE tenant_moves SET apps_done = apps_done + 1, bytes_copied = ? WHERE id = ?`, done, id)
	}
	if ctx.Err() != nil {
		s.abort(parent, mv, ctx, "cancelado")
		return
	}
	// a troca respeita o cancelamento: um Cancel que chega antes do commit vence (a transação é desfeita) e depois dele não há o que cancelar
	if err := s.switchTenant(ctx, mv); err != nil {
		s.abort(parent, mv, ctx, "não foi possível trocar o servidor do tenant: "+safeReason(err))
		return
	}
	s.audit(ctx, "tenant.move.done", mv.TenantID, map[string]any{"from": mv.From, "to": mv.To, "apps": mv.AppsTotal})
	s.log().Info("tenant movido; a cópia antiga espera a confirmação", "tenant", mv.TenantID, "de", mv.From, "para", mv.To)
}

// waitStopped espera que nenhum ambiente do tenant esteja ligado ou ligando.
func (s *TenantMoveService) waitStopped(ctx context.Context, tenantID string) error {
	deadline := time.Now().Add(s.stopTimeout())
	for {
		var n int
		if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM host_placements WHERE tenant_id = ? AND (running = 1 OR pending_since IS NOT NULL)`, tenantID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("os ambientes não desligaram a tempo")
		}
		select {
		case <-ctx.Done():
			return errors.New("cancelado")
		case <-time.After(s.poll()):
		}
	}
}

// copyOne copia um app, com o progresso gravado e a vigia de travada.
func (s *TenantMoveService) copyOne(ctx context.Context, mv *TenantMove, a TenantMoveApp, dst Mover, done *int64) (*AppCopy, error) {
	from, err := s.Store.Get(ctx, a.From)
	if err != nil {
		return nil, err
	}
	srcRT, err := s.Router.runtimeOf(from)
	if err != nil {
		return nil, err
	}
	src, ok := srcRT.(Mover)
	if !ok {
		return nil, errors.New("o servidor de origem não sabe copiar pastas")
	}
	_, _ = s.Store.DB.Write.ExecContext(ctx, `UPDATE tenant_move_apps SET state = 'copying' WHERE move_id = ? AND app_id = ?`, mv.ID, a.AppID)

	actx, acancel := context.WithCancelCause(ctx)
	defer acancel(nil)
	var p progress
	p.last.Store(time.Now().UnixNano())
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(s.poll())
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-actx.Done():
				return
			case <-t.C:
				if time.Since(time.Unix(0, p.last.Load())) > s.stallTimeout() {
					acancel(errStalled)
					return
				}
			}
		}
	}()
	var lastSaved time.Time
	res, cerr := copyApp(actx, a.AppID, src, dst, func(n int64) {
		p.set(n)
		if time.Since(lastSaved) < time.Second {
			return
		}
		lastSaved = time.Now()
		_, _ = s.Store.DB.Write.ExecContext(context.WithoutCancel(ctx), `UPDATE tenant_moves SET bytes_copied = ? WHERE id = ?`, *done+n, mv.ID)
	})
	if cerr != nil {
		if errors.Is(context.Cause(actx), errStalled) {
			return nil, errors.New("a cópia ficou sem progresso e foi cancelada (travada)")
		}
		return nil, cerr
	}
	return res, nil
}

// switchTenant faz a troca atômica: todas as colocações, o servidor do tenant e as linhas de limpeza, numa só transação.
func (s *TenantMoveService) switchTenant(ctx context.Context, mv *TenantMove) error {
	now := s.now()
	tx, err := s.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// só troca se a movimentação ainda está em andamento (um Recover ou um cancelamento a encerrou)
	res, err := tx.ExecContext(ctx, `UPDATE tenant_moves SET state = 'awaiting_cleanup', error = '', finished_at = ? WHERE id = ? AND state IN ('stopping', 'copying')`, now, mv.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("a movimentação foi encerrada antes da troca")
	}
	apps, err := s.moveApps(ctx, tx.QueryContext, mv.ID)
	if err != nil {
		return err
	}
	for _, a := range apps {
		if a.state != AppCopied {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_placements SET host_id = ?, state = 'placed', running = 0, pending_since = NULL, updated_at = ? WHERE app_id = ?`, mv.To, now, a.appID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO host_moves (id, tenant_id, app_id, from_host, to_host, state, files, bytes, copied_bytes, actor_id, started_at, finished_at, tenant_move_id)
			 VALUES (?, ?, ?, ?, ?, 'awaiting_cleanup', ?, ?, ?, '', ?, ?, ?)`,
			db.NewID(), mv.TenantID, a.appID, a.from, mv.To, a.files, a.bytes, a.bytes, mv.StartedAt, now, mv.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tenant_move_apps SET state = 'switched' WHERE move_id = ? AND app_id = ?`, mv.ID, a.appID); err != nil {
			return err
		}
	}
	// apps que já estavam no destino só saem da manutenção
	if _, err := tx.ExecContext(ctx, `UPDATE host_placements SET state = 'placed', updated_at = ? WHERE tenant_id = ? AND state = 'moving'`, now, mv.TenantID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tenants SET host_id = ? WHERE id = ?`, mv.To, mv.TenantID); err != nil {
		return err
	}
	return tx.Commit()
}

type moveAppRow struct {
	appID, from, state string
	files, bytes       int64
}

func (s *TenantMoveService) moveApps(ctx context.Context, query func(context.Context, string, ...any) (*sql.Rows, error), moveID string) ([]moveAppRow, error) {
	rows, err := query(ctx, `SELECT app_id, from_host, state, files, data_bytes + backup_bytes FROM tenant_move_apps WHERE move_id = ? ORDER BY app_id`, moveID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []moveAppRow
	for rows.Next() {
		var a moveAppRow
		if err := rows.Scan(&a.appID, &a.from, &a.state, &a.files, &a.bytes); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// abort encerra a movimentação sem trocar de servidor: remove do destino o que já foi gravado (ainda não é a pasta viva), devolve as
// colocações ao normal e registra o estado final. A origem nunca foi tocada.
func (s *TenantMoveService) abort(parent context.Context, mv *TenantMove, ctx context.Context, why string) {
	state := TMFailed
	if why == "cancelado" || (ctx.Err() != nil && parent.Err() == nil && !errors.Is(context.Cause(ctx), errStalled)) {
		state, why = TMCanceled, "cancelado"
	}
	bg := context.WithoutCancel(parent)
	s.cleanDestination(bg, mv.ID, mv.To, AppCopied, AppCopying)
	appState := AppFailed
	if state == TMCanceled {
		appState = AppCanceled
	}
	now := s.now()
	_, _ = s.Store.DB.Write.ExecContext(bg, `UPDATE tenant_move_apps SET state = ? WHERE move_id = ? AND state IN ('pending', 'copying', 'copied')`, appState, mv.ID)
	_, _ = s.Store.DB.Write.ExecContext(bg, `UPDATE host_placements SET state = 'placed', updated_at = ? WHERE tenant_id = ? AND state = 'moving'`, now, mv.TenantID)
	_, _ = s.Store.DB.Write.ExecContext(bg, `UPDATE tenant_moves SET state = ?, error = ?, finished_at = ? WHERE id = ?`, state, truncate(why, 300), now, mv.ID)
	if state == TMFailed {
		s.audit(bg, "tenant.move.fail", mv.TenantID, map[string]any{"from": mv.From, "to": mv.To, "reason": truncate(why, 200)})
	}
	s.log().Warn("movimentação do tenant encerrada sem trocar de servidor", "tenant", mv.TenantID, "estado", state, "motivo", why)
}

// cleanDestination remove do servidor de destino as pastas dos apps nos estados dados (cópia gravada ou em curso) e os preparos.
func (s *TenantMoveService) cleanDestination(ctx context.Context, moveID, toHost string, states ...string) {
	rt, err := s.Router.RuntimeOfHost(ctx, toHost)
	if err != nil {
		return
	}
	mv, ok := rt.(Mover)
	if !ok {
		return
	}
	apps, err := s.moveApps(ctx, s.Store.DB.Read.QueryContext, moveID)
	if err != nil {
		return
	}
	for _, a := range apps {
		match := false
		for _, st := range states {
			match = match || a.state == st
		}
		if !match {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		_ = rt.RemoveDataDir(dctx, a.appID)
		_ = rt.RemoveAllBackups(dctx, a.appID)
		_ = mv.DiscardImport(dctx, a.appID, docker.KindData)
		_ = mv.DiscardImport(dctx, a.appID, docker.KindBackups)
		cancel()
	}
}
