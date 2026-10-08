package workspaces

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/db"
)

// Clock permite fixar o tempo nos testes.
type Clock func() time.Time

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// Holder é quem detém o bloqueio do editor.
type Holder struct {
	UserID     string
	Name       string
	Since      time.Time
	GraceUntil time.Time // zero se a janela do detentor ainda está aberta
}

// ErrInUse é devolvido quando outra pessoa detém o editor (workspace.in_use).
type ErrInUse struct{ Holder Holder }

func (e *ErrInUse) Error() string { return "o ambiente está em uso por " + e.Holder.Name }
func (e *ErrInUse) APIError() *apierr.Error {
	return apierr.Conflict(apierr.CodeWorkspaceInUse, map[string]any{"user": e.Holder.Name, "since": ts(e.Holder.Since)})
}

// Lock é o bloqueio do editor: uma pessoa por vez, com carência depois que ela fecha a janela.
type Lock struct {
	DB  *db.DB
	Now Clock

	mu sync.Mutex // serializa Acquire: ler e gravar não é uma única operação
}

func (l *Lock) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

type lockRow struct {
	userID     string
	acquiredAt time.Time
	released   bool
	graceUntil time.Time
}

func (r lockRow) freeAt(now time.Time) bool {
	return r.released || (!r.graceUntil.IsZero() && !r.graceUntil.After(now))
}

func (l *Lock) name(ctx context.Context, userID string) string {
	var name, email string
	if err := l.DB.Read.QueryRowContext(ctx, `SELECT name, email FROM users WHERE id=?`, userID).Scan(&name, &email); err != nil {
		return userID
	}
	if name != "" {
		return name
	}
	return email
}

func (l *Lock) read(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, wsID string) (*lockRow, error) {
	var uid, acq string
	var rel, grace sql.NullString
	err := q.QueryRowContext(ctx, `SELECT user_id, acquired_at, released_at, grace_until FROM workspace_locks WHERE workspace_id=?`, wsID).Scan(&uid, &acq, &rel, &grace)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := &lockRow{userID: uid, acquiredAt: parseTS(acq), released: rel.Valid}
	if grace.Valid {
		r.graceUntil = parseTS(grace.String)
	}
	return r, nil
}

// Current devolve quem detém o editor agora, ou nil se está livre (sem bloqueio, liberado ou com carência vencida).
func (l *Lock) Current(ctx context.Context, wsID string) (*Holder, error) {
	r, err := l.read(ctx, l.DB.Read, wsID)
	if err != nil || r == nil || r.freeAt(l.now()) {
		return nil, err
	}
	return &Holder{UserID: r.userID, Name: l.name(ctx, r.userID), Since: r.acquiredAt, GraceUntil: r.graceUntil}, nil
}

func (l *Lock) put(ctx context.Context, wsID, userID string, at time.Time) error {
	_, err := l.DB.Write.ExecContext(ctx, `INSERT INTO workspace_locks (workspace_id, user_id, acquired_at, released_at, grace_until) VALUES (?,?,?,NULL,NULL)
		ON CONFLICT(workspace_id) DO UPDATE SET user_id=excluded.user_id, acquired_at=excluded.acquired_at, released_at=NULL, grace_until=NULL`,
		wsID, userID, ts(at))
	return err
}

// Acquire dá o editor à pessoa: livre, dela mesma (inclusive durante a carência) ou de quem a carência já venceu.
func (l *Lock) Acquire(ctx context.Context, wsID, userID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	r, err := l.read(ctx, l.DB.Write, wsID)
	if err != nil {
		return err
	}
	switch {
	case r == nil:
		return l.put(ctx, wsID, userID, now)
	case r.userID == userID && !r.released:
		if r.graceUntil.IsZero() {
			return nil
		}
		if r.graceUntil.After(now) { // a mesma pessoa voltou durante a carência: mantém o bloqueio
			_, err := l.DB.Write.ExecContext(ctx, `UPDATE workspace_locks SET grace_until=NULL WHERE workspace_id=?`, wsID)
			return err
		}
		return l.put(ctx, wsID, userID, now)
	case r.freeAt(now):
		return l.put(ctx, wsID, userID, now)
	}
	return &ErrInUse{Holder: Holder{UserID: r.userID, Name: l.name(ctx, r.userID), Since: r.acquiredAt, GraceUntil: r.graceUntil}}
}

// BeginGrace inicia a contagem da carência quando o detentor fecha a última janela do editor.
func (l *Lock) BeginGrace(ctx context.Context, wsID, userID string, grace time.Duration) error {
	_, err := l.DB.Write.ExecContext(ctx,
		`UPDATE workspace_locks SET grace_until=? WHERE workspace_id=? AND user_id=? AND released_at IS NULL AND grace_until IS NULL`,
		ts(l.now().Add(grace)), wsID, userID)
	return err
}

// Release libera o bloqueio na hora (ação manual do admin).
func (l *Lock) Release(ctx context.Context, wsID string) error {
	_, err := l.DB.Write.ExecContext(ctx, `UPDATE workspace_locks SET released_at=? WHERE workspace_id=? AND released_at IS NULL`, ts(l.now()), wsID)
	return err
}

// ReleaseIfHeldBy libera o bloqueio de uma pessoa (acesso revogado ou ambiente parado).
func (l *Lock) ReleaseIfHeldBy(ctx context.Context, wsID, userID string) error {
	_, err := l.DB.Write.ExecContext(ctx, `UPDATE workspace_locks SET released_at=? WHERE workspace_id=? AND user_id=? AND released_at IS NULL`, ts(l.now()), wsID, userID)
	return err
}

// HolderAt devolve quem detinha o editor no instante t, tolerando slack depois de a pessoa liberar ou fechar a janela
// (o aviso de push chega alguns segundos depois do envio). Só o último bloqueio fica registrado, então vale para envios
// recentes. Devolve nil se ninguém detinha o editor.
func (l *Lock) HolderAt(ctx context.Context, wsID string, t time.Time, slack time.Duration) (*Holder, error) {
	var uid, acq string
	var rel, grace sql.NullString
	err := l.DB.Read.QueryRowContext(ctx, `SELECT user_id, acquired_at, released_at, grace_until FROM workspace_locks WHERE workspace_id=?`, wsID).Scan(&uid, &acq, &rel, &grace)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	since := parseTS(acq)
	if since.After(t) {
		return nil, nil
	}
	var end time.Time
	switch {
	case rel.Valid:
		end = parseTS(rel.String)
	case grace.Valid:
		end = parseTS(grace.String)
	}
	if !end.IsZero() && end.Add(slack).Before(t) {
		return nil, nil
	}
	return &Holder{UserID: uid, Name: l.name(ctx, uid), Since: since, GraceUntil: end}, nil
}
