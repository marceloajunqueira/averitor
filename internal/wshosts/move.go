package wshosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// Estados de um movimento (host_moves.state).
const (
	MoveCopying         = "copying"
	MoveVerifying       = "verifying"
	MoveAwaitingCleanup = "awaiting_cleanup"
	MoveDone            = "done"
	MoveFailed          = "failed"
	MoveCanceled        = "canceled"
)

// Erros de movimento.
var (
	ErrMoveRefused  = errors.New("host.move_refused")
	ErrMoveNotFound = errors.New("host.move_not_found")
)

// MoveRefusedError diz por que o movimento não pode começar (FR-021).
type MoveRefusedError struct{ Reason string }

func (e *MoveRefusedError) Error() string   { return "movimento recusado: " + e.Reason }
func (e *MoveRefusedError) Is(t error) bool { return t == ErrMoveRefused }

// MovingError impede ligar um ambiente enquanto a pasta dele é copiada; o ambiente só continua desligado.
type MovingError struct{}

func (e *MovingError) Error() string   { return "o ambiente está sendo movido para outro servidor" }
func (e *MovingError) HostDown() bool  { return true }
func (e *MovingError) Is(t error) bool { return t == ErrMoveRefused }

// APIError diz à pessoa que o tenant está em manutenção, sem nomes de servidor.
func (e *MovingError) APIError() *apierr.Error { return apierr.Conflict("tenant.moving", nil) }

// MoveEnv são as conferências que dependem do ambiente em si (o serviço de ambientes e o de backups).
type MoveEnv interface {
	// Stopped diz se o ambiente está desligado agora.
	Stopped(ctx context.Context, tenantID, appID string) (bool, error)
	// BackupBusy diz se há backup ou restauração do ambiente em andamento.
	BackupBusy(appID string) bool
}

// MoveView é um movimento como a operação o vê.
type MoveView struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenantId"`
	AppID       string `json:"appId"`
	From        string `json:"from"`
	To          string `json:"to"`
	State       string `json:"state"`
	Files       int64  `json:"files"`
	Bytes       int64  `json:"bytes"`
	CopiedBytes int64  `json:"copiedBytes"`
	Error       string `json:"error,omitempty"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
}

// MoveService move um ambiente DESLIGADO de um host para outro (US7): copia a pasta pela central, confere e só então troca o host;
// a cópia antiga só é apagada com confirmação. Falha, cancelamento ou reinício da central deixam o ambiente intacto na origem.
type MoveService struct {
	Store  *Store
	Router *Router
	Env    MoveEnv
	Log    *slog.Logger
	// Ctx é o contexto do processo: a cópia segue depois que a requisição termina.
	Ctx context.Context

	mu      sync.Mutex
	cancels map[string]context.CancelFunc // appID → cancelamento da cópia em andamento
}

func (m *MoveService) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

const moveCols = `id, tenant_id, app_id, from_host, to_host, state, files, bytes, copied_bytes, error, started_at, COALESCE(finished_at, '')`

func scanMove(r scanner) (*MoveView, error) {
	var v MoveView
	err := r.Scan(&v.ID, &v.TenantID, &v.AppID, &v.From, &v.To, &v.State, &v.Files, &v.Bytes, &v.CopiedBytes, &v.Error, &v.StartedAt, &v.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMoveNotFound
	}
	return &v, err
}

// Latest devolve o movimento mais recente do ambiente.
func (m *MoveService) Latest(ctx context.Context, appID string) (*MoveView, error) {
	return scanMove(m.Store.DB.Read.QueryRowContext(ctx, `SELECT `+moveCols+` FROM host_moves WHERE app_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 1`, appID))
}

func refuse(reason string) error { return &MoveRefusedError{Reason: reason} }

// Start valida e inicia o movimento do ambiente para o host de destino; a cópia roda em segundo plano.
func (m *MoveService) Start(ctx context.Context, actor, appID, toHost string) (*MoveView, error) {
	pl, err := m.Store.PlacementOf(ctx, appID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, refuse("o ambiente ainda não tem pasta em nenhum servidor")
	}
	if err != nil {
		return nil, err
	}
	if pl.State != "placed" {
		return nil, refuse("o ambiente não está num estado que permita mover")
	}
	if pl.HostID == toHost {
		return nil, refuse("o destino é o servidor atual")
	}
	var old int
	if err := m.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_moves WHERE app_id = ? AND state = 'awaiting_cleanup'`, appID).Scan(&old); err != nil {
		return nil, err
	} else if old > 0 {
		return nil, refuse("confirme a limpeza da cópia antiga do último movimento antes de mover de novo")
	}
	from, err := m.Store.Get(ctx, pl.HostID)
	if err != nil {
		return nil, err
	}
	to, err := m.Store.Get(ctx, toHost)
	if err != nil {
		return nil, err
	}
	if from.State == StateLost {
		return nil, refuse("o servidor de origem foi declarado perdido (recrie o ambiente)")
	}
	if from.UnreachableSince != "" {
		return nil, &HostUnavailableError{HostID: from.ID}
	}
	if !eligible(to) {
		return nil, refuse("o servidor de destino não está disponível para receber ambientes")
	}
	if pl.Running {
		return nil, refuse("o ambiente está ligado")
	}
	if m.Env != nil {
		stopped, err := m.Env.Stopped(ctx, pl.TenantID, appID)
		if err != nil {
			return nil, err
		}
		if !stopped {
			return nil, refuse("o ambiente está ligado")
		}
		if m.Env.BackupBusy(appID) {
			return nil, refuse("há backup ou restauração em andamento")
		}
	}
	if to.Kind == KindRemote && to.ImageDigest == "" {
		return nil, refuse("o servidor de destino não tem a imagem do ambiente")
	}
	if to.DiskTotal == 0 || usedDisk(to)+pl.DiskBytes > diskCap(to) {
		return nil, refuse("o servidor de destino não tem espaço")
	}

	id := db.NewID()
	now := m.Store.now()
	tx, err := m.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO host_moves (id, tenant_id, app_id, from_host, to_host, state, actor_id, started_at) VALUES (?, ?, ?, ?, ?, 'copying', ?, ?)`,
		id, pl.TenantID, appID, from.ID, to.ID, actor, now); err != nil {
		if isUnique(err) {
			return nil, refuse("já há um movimento deste ambiente em andamento")
		}
		return nil, err
	}
	if res, err := tx.ExecContext(ctx, `UPDATE host_placements SET state = 'moving', updated_at = ? WHERE app_id = ? AND state = 'placed' AND running = 0`, now, appID); err != nil {
		return nil, err
	} else if n, _ := res.RowsAffected(); n == 0 {
		return nil, refuse("o ambiente mudou de estado")
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	base := m.Ctx
	if base == nil {
		base = context.Background()
	}
	cctx, cancel := context.WithCancel(base)
	m.mu.Lock()
	if m.cancels == nil {
		m.cancels = map[string]context.CancelFunc{}
	}
	m.cancels[appID] = cancel
	m.mu.Unlock()
	go m.run(cctx, id, appID, from, to)
	return m.Latest(ctx, appID)
}

func (m *MoveService) finish(appID string) {
	m.mu.Lock()
	if c, ok := m.cancels[appID]; ok {
		c()
		delete(m.cancels, appID)
	}
	m.mu.Unlock()
}

// fail encerra o movimento sem trocar de host: o ambiente fica como estava, na origem.
func (m *MoveService) fail(ctx context.Context, id, appID, state, why string, to HostRuntime) {
	bg := context.WithoutCancel(ctx)
	if mv, ok := to.(Mover); ok {
		dctx, cancel := context.WithTimeout(bg, time.Minute)
		_ = mv.DiscardImport(dctx, appID)
		cancel()
	}
	now := m.Store.now()
	_, _ = m.Store.DB.Write.ExecContext(bg, `UPDATE host_moves SET state = ?, error = ?, finished_at = ? WHERE id = ?`, state, truncate(why, 300), now, id)
	_, _ = m.Store.DB.Write.ExecContext(bg, `UPDATE host_placements SET state = 'placed', updated_at = ? WHERE app_id = ? AND state = 'moving'`, now, appID)
	m.finish(appID)
}

func (m *MoveService) run(ctx context.Context, id, appID string, from, to *Host) {
	srcRT, err := m.Router.runtimeOf(from)
	if err != nil {
		m.fail(ctx, id, appID, MoveFailed, safeReason(err), nil)
		return
	}
	dstRT, err := m.Router.runtimeOf(to)
	if err != nil {
		m.fail(ctx, id, appID, MoveFailed, safeReason(err), nil)
		return
	}
	src, ok1 := srcRT.(Mover)
	dst, ok2 := dstRT.(Mover)
	if !ok1 || !ok2 {
		m.fail(ctx, id, appID, MoveFailed, "um dos servidores não sabe copiar pastas", dstRT)
		return
	}

	counter := docker.NewCounter()
	var lastSaved time.Time
	counter.OnBytes = func(n int64) {
		if time.Since(lastSaved) < time.Second {
			return
		}
		lastSaved = time.Now()
		_, _ = m.Store.DB.Write.ExecContext(context.WithoutCancel(ctx), `UPDATE host_moves SET copied_bytes = ? WHERE id = ?`, n, id)
	}
	pr, pw := io.Pipe()
	exportDone := make(chan error, 1)
	go func() {
		err := src.ExportData(ctx, appID, io.MultiWriter(counter, pw))
		_ = pw.CloseWithError(err)
		exportDone <- err
	}()
	got, importErr := dst.ImportData(ctx, appID, pr)
	_ = pr.CloseWithError(importErr) // se a importação falhou, a exportação não fica presa escrevendo
	exportErr := <-exportDone
	want, countErr := counter.Finish(exportErr)

	if ctx.Err() != nil {
		m.fail(ctx, id, appID, MoveCanceled, "cancelado", dstRT)
		return
	}
	switch {
	case exportErr != nil:
		m.fail(ctx, id, appID, MoveFailed, "falha ao ler a origem: "+safeReason(exportErr), dstRT)
		return
	case importErr != nil:
		m.fail(ctx, id, appID, MoveFailed, "falha ao gravar o destino: "+safeReason(importErr), dstRT)
		return
	case countErr != nil:
		m.fail(ctx, id, appID, MoveFailed, countErr.Error(), dstRT)
		return
	}
	_, _ = m.Store.DB.Write.ExecContext(ctx, `UPDATE host_moves SET state = 'verifying', files = ?, bytes = ?, sha256 = ?, copied_bytes = ? WHERE id = ?`, want.Files, want.Bytes, want.SHA256, want.Bytes, id)
	if got.Files != want.Files || got.Bytes != want.Bytes {
		m.fail(ctx, id, appID, MoveFailed, fmt.Sprintf("a conferência falhou: o destino tem %d arquivos e %d bytes, a origem %d e %d", got.Files, got.Bytes, want.Files, want.Bytes), dstRT)
		return
	}
	if err := dst.CommitImport(ctx, appID); err != nil {
		m.fail(ctx, id, appID, MoveFailed, "não foi possível concluir no destino: "+safeReason(err), dstRT)
		return
	}
	// a cópia conferiu e foi gravada no destino: o ambiente passa ao novo host; a pasta antiga espera a confirmação
	now := m.Store.now()
	tx, err := m.Store.DB.Write.BeginTx(context.WithoutCancel(ctx), nil)
	if err == nil {
		_, e1 := tx.Exec(`UPDATE host_placements SET host_id = ?, state = 'placed', running = 0, pending_since = NULL, updated_at = ? WHERE app_id = ?`, to.ID, now, appID)
		_, e2 := tx.Exec(`UPDATE host_moves SET state = 'awaiting_cleanup', error = '', finished_at = ? WHERE id = ?`, now, id)
		if err = errors.Join(e1, e2); err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		m.log().Error("o movimento foi copiado, mas o registro não pôde ser atualizado", "app", appID, "err", err)
	}
	m.finish(appID)
}

// ConfirmCleanup apaga a pasta antiga no host de origem (depois de o movimento ter sido conferido e confirmado pelo super admin).
func (m *MoveService) ConfirmCleanup(ctx context.Context, appID string) error {
	mv, err := scanMove(m.Store.DB.Read.QueryRowContext(ctx, `SELECT `+moveCols+` FROM host_moves WHERE app_id = ? AND state = 'awaiting_cleanup' ORDER BY started_at DESC, rowid DESC LIMIT 1`, appID))
	if errors.Is(err, ErrMoveNotFound) {
		return refuse("não há cópia antiga esperando confirmação")
	}
	if err != nil {
		return err
	}
	return m.cleanOld(ctx, mv)
}

// CleanupPending apaga as cópias antigas que ainda esperam confirmação quando o ambiente é removido (FR-023): sem isto, os dados
// de um app ou tenant apagado ficariam para sempre no servidor de origem.
func (m *MoveService) CleanupPending(ctx context.Context, appID string) error {
	rows, err := m.Store.DB.Read.QueryContext(ctx, `SELECT `+moveCols+` FROM host_moves WHERE app_id = ? AND state = 'awaiting_cleanup'`, appID)
	if err != nil {
		return err
	}
	var pending []*MoveView
	for rows.Next() {
		var v MoveView
		if err := rows.Scan(&v.ID, &v.TenantID, &v.AppID, &v.From, &v.To, &v.State, &v.Files, &v.Bytes, &v.CopiedBytes, &v.Error, &v.StartedAt, &v.FinishedAt); err != nil {
			_ = rows.Close()
			return err
		}
		pending = append(pending, &v)
	}
	_ = rows.Close()
	for _, mv := range pending {
		if err := m.cleanOld(ctx, mv, true); err != nil {
			return err
		}
	}
	return nil
}

// cleanOld apaga a pasta e os backups antigos no host de origem, mas só se o ambiente ainda vive no destino do movimento: se a
// colocação mudou (host perdido e recriado, por exemplo), a pasta da origem pode ser a atual e nada é apagado. A origem é
// apagada por inteiro quando force é verdadeiro (remoção do app).
func (m *MoveService) cleanOld(ctx context.Context, mv *MoveView, force ...bool) error {
	pl, perr := m.Store.PlacementOf(ctx, mv.AppID)
	stillThere := perr == nil && pl.HostID == mv.To
	removing := len(force) > 0 && force[0]
	if h, err := m.Store.Get(ctx, mv.From); err == nil && h.State != StateLost && (stillThere || removing) {
		rt, err := m.Router.RuntimeOfHost(ctx, mv.From)
		if err != nil {
			return err
		}
		dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := rt.RemoveDataDir(dctx, mv.AppID); err != nil {
			return err
		}
		if err := rt.RemoveAllBackups(dctx, mv.AppID); err != nil {
			return err
		}
	}
	_, err := m.Store.DB.Write.ExecContext(ctx, `UPDATE host_moves SET state = 'done' WHERE id = ?`, mv.ID)
	return err
}

// Cancel interrompe a cópia em andamento; o ambiente fica intacto na origem.
func (m *MoveService) Cancel(ctx context.Context, appID string) error {
	mv, err := m.Latest(ctx, appID)
	if err != nil {
		return err
	}
	if mv.State != MoveCopying && mv.State != MoveVerifying {
		return refuse("não há movimento em andamento")
	}
	m.mu.Lock()
	c := m.cancels[appID]
	m.mu.Unlock()
	if c == nil { // o processo reiniciou no meio: nada corre, só o registro precisa ser corrigido
		return m.Recover(ctx)
	}
	c()
	return nil
}

// discardInterrupted apaga, em segundo plano e sem insistir, a pasta de preparo que um movimento interrompido deixou no destino
// (a morte do contêiner auxiliar impede que ele mesmo a limpe).
func (m *MoveService) discardInterrupted(ctx context.Context) {
	rows, err := m.Store.DB.Read.QueryContext(ctx, `SELECT app_id, to_host FROM host_moves WHERE state IN ('copying', 'verifying')`)
	if err != nil {
		return
	}
	type target struct{ app, host string }
	var list []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.app, &t.host) == nil {
			list = append(list, t)
		}
	}
	_ = rows.Close()
	if len(list) == 0 {
		return
	}
	go func() {
		for _, t := range list {
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			if rt, err := m.Router.RuntimeOfHost(dctx, t.host); err == nil {
				if mv, ok := rt.(Mover); ok {
					_ = mv.DiscardImport(dctx, t.app)
				}
			}
			cancel()
		}
	}()
}

// Recover, ao subir a central, encerra como "failed" os movimentos que a reinicialização interrompeu e devolve os ambientes
// ao estado normal: a pasta de origem nunca foi tocada, então nada se perde.
func (m *MoveService) Recover(ctx context.Context) error {
	now := m.Store.now()
	m.discardInterrupted(ctx)
	if _, err := m.Store.DB.Write.ExecContext(ctx, `UPDATE host_moves SET state = 'failed', error = 'interrompido', finished_at = ? WHERE state IN ('copying', 'verifying')`, now); err != nil {
		return err
	}
	_, err := m.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET state = 'placed', updated_at = ? WHERE state = 'moving' AND app_id NOT IN (SELECT app_id FROM host_moves WHERE state IN ('copying', 'verifying'))`, now)
	return err
}
