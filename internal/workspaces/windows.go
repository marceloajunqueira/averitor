package workspaces

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/settings"
)

// Tipos de janela e motivos de fechamento (data-model.md).
const (
	KindEditor   = "editor"
	KindTerminal = "terminal"

	ReasonUser       = "user"
	ReasonDisconnect = "disconnect"
	ReasonIdle       = "idle"
	ReasonTakeover   = "takeover"
	ReasonStopped    = "stopped"
	ReasonRevoked    = "revoked"
)

// HeartbeatInterval é a cadência do heartbeat feito pela moldura do editor; uma janela sem heartbeat
// por HeartbeatTimeout é tratada como fechada.
const (
	HeartbeatInterval = 15 * time.Second
	HeartbeatTimeout  = 45 * time.Second
)

// ErrWindowNotFound indica janela inexistente ou de outra pessoa.
var ErrWindowNotFound = errors.New("janela não encontrada")

// Windows registra as janelas abertas (editor e terminal) e faz valer o TTL, a carência e a inatividade.
type Windows struct {
	DB       *db.DB
	Apps     *apps.Repo
	Lock     *Lock
	Settings *settings.Service
	Now      Clock
	// OnLastClosed (opcional) roda quando a última janela do ambiente fecha; o serviço do ambiente o usa para auditar o
	// que a IA fez (Service.OnLastWindowClosed).
	OnLastClosed func(ctx context.Context, wsID string)
}

func (w *Windows) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// HeartbeatState é a resposta ao heartbeat: a moldura mostra o aviso conforme o motivo.
type HeartbeatState struct {
	Open   bool   `json:"open"`
	Reason string `json:"reason,omitempty"`
}

func (w *Windows) org(ctx context.Context, wsID string) (string, error) {
	var org string
	err := w.DB.Read.QueryRowContext(ctx, `SELECT org_id FROM workspaces WHERE id=?`, wsID).Scan(&org)
	return org, err
}

// Open registra uma janela e cancela a contagem do TTL.
func (w *Windows) Open(ctx context.Context, wsID, userID, kind string) (string, error) {
	id, now := db.NewID(), ts(w.now())
	if _, err := w.DB.Write.ExecContext(ctx,
		`INSERT INTO window_sessions (id, workspace_id, user_id, kind, opened_at, last_heartbeat_at, last_activity_at) VALUES (?,?,?,?,?,?,?)`,
		id, wsID, userID, kind, now, now, now); err != nil {
		return "", err
	}
	if err := w.Apps.SetTTLStart(ctx, wsID, ""); err != nil {
		return "", err
	}
	return id, nil
}

// Heartbeat renova a janela; active indica que a pessoa interagiu desde o último heartbeat.
func (w *Windows) Heartbeat(ctx context.Context, windowID, userID string, active bool) (HeartbeatState, error) {
	var owner string
	var closed sql.NullString
	var reason sql.NullString
	err := w.DB.Read.QueryRowContext(ctx, `SELECT user_id, closed_at, closed_reason FROM window_sessions WHERE id=?`, windowID).Scan(&owner, &closed, &reason)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		return HeartbeatState{}, ErrWindowNotFound
	}
	if err != nil {
		return HeartbeatState{}, err
	}
	if closed.Valid {
		return HeartbeatState{Open: false, Reason: reason.String}, nil
	}
	q, args := `UPDATE window_sessions SET last_heartbeat_at=? WHERE id=? AND closed_at IS NULL`, []any{ts(w.now()), windowID}
	if active {
		q, args = `UPDATE window_sessions SET last_heartbeat_at=?, last_activity_at=? WHERE id=? AND closed_at IS NULL`, []any{ts(w.now()), ts(w.now()), windowID}
	}
	_, err = w.DB.Write.ExecContext(ctx, q, args...)
	return HeartbeatState{Open: true}, err
}

// Activity registra atividade percebida pelo proxy (requisições e quadros de WebSocket) nas janelas do editor da pessoa.
func (w *Windows) Activity(ctx context.Context, wsID, userID string) error {
	_, err := w.DB.Write.ExecContext(ctx,
		`UPDATE window_sessions SET last_activity_at=? WHERE workspace_id=? AND user_id=? AND kind='editor' AND closed_at IS NULL`, ts(w.now()), wsID, userID)
	return err
}

// Close fecha uma janela (a pessoa fechou a aba) e aplica os efeitos: carência do bloqueio e início do TTL.
func (w *Windows) Close(ctx context.Context, windowID, userID, reason string) error {
	var wsID string
	err := w.DB.Read.QueryRowContext(ctx, `SELECT workspace_id FROM window_sessions WHERE id=? AND user_id=?`, windowID, userID).Scan(&wsID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrWindowNotFound
	}
	if err != nil {
		return err
	}
	if _, err := w.DB.Write.ExecContext(ctx, `UPDATE window_sessions SET closed_at=?, closed_reason=? WHERE id=? AND closed_at IS NULL`, ts(w.now()), reason, windowID); err != nil {
		return err
	}
	return w.settle(ctx, wsID)
}

// CloseAll fecha todas as janelas abertas do ambiente (ou só as de uma pessoa, se userID não é vazio).
func (w *Windows) CloseAll(ctx context.Context, wsID, userID, reason string) error {
	q, args := `UPDATE window_sessions SET closed_at=?, closed_reason=? WHERE workspace_id=? AND closed_at IS NULL`, []any{ts(w.now()), reason, wsID}
	if userID != "" {
		q += ` AND user_id=?`
		args = append(args, userID)
	}
	if _, err := w.DB.Write.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	return w.settle(ctx, wsID)
}

// settle recalcula, depois de fechar janelas, a carência do editor e o início do TTL.
func (w *Windows) settle(ctx context.Context, wsID string) error {
	org, err := w.org(ctx, wsID)
	if err != nil {
		return err
	}
	st, err := w.Settings.Get(ctx, org)
	if err != nil {
		return err
	}
	if h, err := w.Lock.Current(ctx, wsID); err != nil {
		return err
	} else if h != nil && h.GraceUntil.IsZero() {
		var n int
		if err := w.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM window_sessions WHERE workspace_id=? AND user_id=? AND kind='editor' AND closed_at IS NULL`, wsID, h.UserID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if err := w.Lock.BeginGrace(ctx, wsID, h.UserID, time.Duration(st.GraceMinutes)*time.Minute); err != nil {
				return err
			}
		}
	}
	var open int
	if err := w.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM window_sessions WHERE workspace_id=? AND closed_at IS NULL`, wsID).Scan(&open); err != nil {
		return err
	}
	if open == 0 {
		if w.OnLastClosed != nil {
			w.OnLastClosed(ctx, wsID)
		}
		var cur sql.NullString
		if err := w.DB.Read.QueryRowContext(ctx, `SELECT ttl_started_at FROM workspaces WHERE id=?`, wsID).Scan(&cur); err != nil {
			return err
		}
		if !cur.Valid {
			return w.Apps.SetTTLStart(ctx, wsID, ts(w.now()))
		}
	}
	return nil
}

// Sweep fecha as janelas sem heartbeat (queda de conexão) e as sem atividade da pessoa (inatividade).
func (w *Windows) Sweep(ctx context.Context) error {
	type win struct{ id, ws, org string }
	closeSet := func(rows *sql.Rows, reason string, touched map[string]bool) error {
		var list []win
		for rows.Next() {
			var x win
			if err := rows.Scan(&x.id, &x.ws); err != nil {
				rows.Close()
				return err
			}
			list = append(list, x)
		}
		rows.Close()
		for _, x := range list {
			if _, err := w.DB.Write.ExecContext(ctx, `UPDATE window_sessions SET closed_at=?, closed_reason=? WHERE id=? AND closed_at IS NULL`, ts(w.now()), reason, x.id); err != nil {
				return err
			}
			touched[x.ws] = true
		}
		return nil
	}
	touched := map[string]bool{}
	rows, err := w.DB.Read.QueryContext(ctx, `SELECT id, workspace_id FROM window_sessions WHERE closed_at IS NULL AND last_heartbeat_at < ?`, ts(w.now().Add(-HeartbeatTimeout)))
	if err != nil {
		return err
	}
	if err := closeSet(rows, ReasonDisconnect, touched); err != nil {
		return err
	}

	// inatividade: o limite vem das configurações de cada organização
	orgRows, err := w.DB.Read.QueryContext(ctx, `SELECT DISTINCT w.org_id FROM window_sessions s JOIN workspaces w ON w.id = s.workspace_id WHERE s.closed_at IS NULL`)
	if err != nil {
		return err
	}
	var orgs []string
	for orgRows.Next() {
		var o string
		if err := orgRows.Scan(&o); err != nil {
			orgRows.Close()
			return err
		}
		orgs = append(orgs, o)
	}
	orgRows.Close()
	for _, org := range orgs {
		st, err := w.Settings.Get(ctx, org)
		if err != nil {
			return err
		}
		cutoff := ts(w.now().Add(-time.Duration(st.WindowIdleMinutes) * time.Minute))
		rows, err := w.DB.Read.QueryContext(ctx,
			`SELECT s.id, s.workspace_id FROM window_sessions s JOIN workspaces w ON w.id = s.workspace_id
			 WHERE s.closed_at IS NULL AND w.org_id=? AND s.last_activity_at < ?`, org, cutoff)
		if err != nil {
			return err
		}
		if err := closeSet(rows, ReasonIdle, touched); err != nil {
			return err
		}
	}
	for wsID := range touched {
		if err := w.settle(ctx, wsID); err != nil {
			return err
		}
	}
	return nil
}

// OpenCount conta as janelas abertas do ambiente.
func (w *Windows) OpenCount(ctx context.Context, wsID string) (int, error) {
	var n int
	err := w.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM window_sessions WHERE workspace_id=? AND closed_at IS NULL`, wsID).Scan(&n)
	return n, err
}
