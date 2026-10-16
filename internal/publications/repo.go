// Package publications guarda cada tentativa de publicação de um app (etapas, resultado, trecho do log) e acompanha o
// destino de publicação até o resultado final (spec 002).
package publications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Origens de uma publicação.
const (
	SourcePush     = "push"
	SourceManual   = "manual"
	SourceEnvApply = "env_apply"
	SourceRestart  = "restart"
	SourceRollback = "rollback"
	SourceUnpin    = "unpin"
	SourceRetry    = "retry"
)

// Estados de uma publicação.
const (
	StateQueued    = "queued"
	StateRunning   = "running"
	StateSuccess   = "success"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

var (
	ErrNotFound   = errors.New("publicação não encontrada")
	ErrInProgress = errors.New("já há uma publicação em andamento")
)

// StageAt registra a hora em que uma etapa começou.
type StageAt struct {
	Stage string `json:"stage"`
	At    string `json:"at"`
}

// Publication é uma tentativa de colocar uma versão no ar.
type Publication struct {
	ID            string
	OrgID         string
	AppID         string
	Source        string
	PushID        string
	CommitSHA     string
	CommitMessage string
	State         string
	Stage         string
	FailedStage   string
	RemoteRef     string
	Active        bool
	StartedAt     string
	FinishedAt    string
	Stages        []StageAt
	LogTail       string
	LogTruncated  bool
	CreatedBy     string
}

// Final diz se a publicação terminou.
func (p Publication) Final() bool {
	return p.State == StateSuccess || p.State == StateFailed || p.State == StateCancelled
}

// Repo acessa a tabela publications.
type Repo struct{ db *db.DB }

func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

const cols = `id, org_id, app_id, source, COALESCE(push_id, ''), commit_sha, commit_message, state, stage, failed_stage, remote_ref,
	active, started_at, COALESCE(finished_at, ''), stage_log, log_tail, log_truncated, COALESCE(created_by, '')`

func scan(row interface{ Scan(...any) error }) (*Publication, error) {
	var p Publication
	var active, trunc int
	var stages string
	if err := row.Scan(&p.ID, &p.OrgID, &p.AppID, &p.Source, &p.PushID, &p.CommitSHA, &p.CommitMessage, &p.State, &p.Stage,
		&p.FailedStage, &p.RemoteRef, &active, &p.StartedAt, &p.FinishedAt, &stages, &p.LogTail, &trunc, &p.CreatedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.Active, p.LogTruncated = active != 0, trunc != 0
	_ = json.Unmarshal([]byte(stages), &p.Stages)
	return &p, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Create abre uma publicação em estado queued. Com replace, uma publicação queued/running do mesmo app é marcada como
// cancelled (a mais recente prevalece, como num push seguido de outro); sem replace, devolve ErrInProgress.
func (r *Repo) Create(ctx context.Context, p *Publication, replace bool) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	now := db.Now()
	p.State, p.Stage, p.StartedAt = StateQueued, "queued", now
	p.Stages = []StageAt{{Stage: "queued", At: now}}
	stages, _ := json.Marshal(p.Stages)

	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if replace {
		if _, err := tx.ExecContext(ctx, `UPDATE publications SET state = 'cancelled', finished_at = ? WHERE app_id = ? AND state IN ('queued', 'running')`, now, p.AppID); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO publications
		(id, org_id, app_id, source, push_id, commit_sha, commit_message, state, stage, remote_ref, started_at, stage_log, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'queued', 'queued', ?, ?, ?, ?)`,
		p.ID, p.OrgID, p.AppID, p.Source, nullable(p.PushID), p.CommitSHA, truncate(p.CommitMessage, 200), p.RemoteRef, now, string(stages), nullable(p.CreatedBy))
	if err != nil {
		if strings.Contains(err.Error(), "publications.app_id") || strings.Contains(err.Error(), "publications_one_running") {
			return ErrInProgress
		}
		return err
	}
	return tx.Commit()
}

func truncate(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func (r *Repo) Get(ctx context.Context, appID, id string) (*Publication, error) {
	return scan(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM publications WHERE app_id = ? AND id = ?`, appID, id))
}

// InProgress devolve a publicação queued/running do app, ou nil.
func (r *Repo) InProgress(ctx context.Context, appID string) (*Publication, error) {
	p, err := scan(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM publications WHERE app_id = ? AND state IN ('queued', 'running')`, appID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return p, err
}

// Active devolve a publicação em uso (a última que terminou com sucesso), ou nil.
func (r *Repo) Active(ctx context.Context, appID string) (*Publication, error) {
	p, err := scan(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM publications WHERE app_id = ? AND active = 1`, appID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return p, err
}

// Latest devolve a publicação mais recente (qualquer estado), ou nil.
func (r *Repo) Latest(ctx context.Context, appID string) (*Publication, error) {
	p, err := scan(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM publications WHERE app_id = ? ORDER BY started_at DESC, id DESC LIMIT 1`, appID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return p, err
}

// List devolve as publicações do app, as mais recentes primeiro.
func (r *Repo) List(ctx context.Context, appID string, limit int) ([]Publication, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := r.db.Read.QueryContext(ctx, `SELECT `+cols+` FROM publications WHERE app_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Publication
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// SetRemote grava o identificador da publicação no destino e, quando conhecido, o commit.
func (r *Repo) SetRemote(ctx context.Context, id, remoteRef, commit string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE publications SET remote_ref = ?, commit_sha = CASE WHEN ? != '' THEN ? ELSE commit_sha END WHERE id = ?`,
		remoteRef, commit, commit, id)
	return err
}

// SetStage registra a etapa atual (só acrescenta ao stage_log quando muda) e marca a publicação como running.
func (r *Repo) SetStage(ctx context.Context, id, stage string) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var cur, raw, state string
	if err := tx.QueryRowContext(ctx, `SELECT stage, stage_log, state FROM publications WHERE id = ?`, id).Scan(&cur, &raw, &state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if state != StateQueued && state != StateRunning {
		return nil // já terminou ou foi substituída
	}
	if cur != stage || state == StateQueued && stage != "queued" {
		var stages []StageAt
		_ = json.Unmarshal([]byte(raw), &stages)
		if cur != stage {
			stages = append(stages, StageAt{Stage: stage, At: db.Now()})
		}
		b, _ := json.Marshal(stages)
		newState := StateRunning
		if stage == "queued" {
			newState = StateQueued
		}
		if _, err := tx.ExecContext(ctx, `UPDATE publications SET stage = ?, stage_log = ?, state = ? WHERE id = ?`, stage, string(b), newState, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Result é o desfecho de uma publicação.
type Result struct {
	State        string // success, failed ou cancelled
	FailedStage  string
	LogTail      string
	LogTruncated bool
}

// Finish encerra a publicação. Em sucesso ela vira a ativa do app; em falha ou cancelamento a ativa não muda.
func (r *Repo) Finish(ctx context.Context, id string, res Result) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var appID, raw, state string
	if err := tx.QueryRowContext(ctx, `SELECT app_id, stage_log, state FROM publications WHERE id = ?`, id).Scan(&appID, &raw, &state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if state == StateCancelled || state == StateSuccess || state == StateFailed {
		return nil
	}
	now := db.Now()
	stage := "failed"
	switch res.State {
	case StateSuccess:
		stage = "live"
	case StateCancelled:
		stage = "failed"
	}
	var stages []StageAt
	_ = json.Unmarshal([]byte(raw), &stages)
	if len(stages) == 0 || stages[len(stages)-1].Stage != stage {
		stages = append(stages, StageAt{Stage: stage, At: now})
	}
	b, _ := json.Marshal(stages)
	if res.State == StateSuccess {
		if _, err := tx.ExecContext(ctx, `UPDATE publications SET active = 0 WHERE app_id = ? AND active = 1`, appID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE publications SET state = ?, stage = ?, failed_stage = ?, finished_at = ?, stage_log = ?, log_tail = ?, log_truncated = ?, active = ? WHERE id = ?`,
		res.State, stage, res.FailedStage, now, string(b), res.LogTail, boolInt(res.LogTruncated), boolInt(res.State == StateSuccess), id); err != nil {
		return err
	}
	return tx.Commit()
}

// Purge apaga publicações acima de keepPerApp por app ou mais antigas que olderThan, preservando a ativa, a que está em
// andamento e a última que falhou de cada app. Devolve quantas apagou.
func (r *Repo) Purge(ctx context.Context, orgID string, keepPerApp int, olderThan time.Time) (int64, error) {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM publications
		WHERE org_id = ? AND active = 0 AND state NOT IN ('queued', 'running')
		  AND id NOT IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY app_id ORDER BY started_at DESC) AS rn
				FROM publications WHERE org_id = ? AND state = 'failed') WHERE rn = 1)
		  AND (started_at < ? OR id IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY app_id ORDER BY started_at DESC) AS rn
				FROM publications WHERE org_id = ?) WHERE rn > ?))`,
		orgID, orgID, olderThan.UTC().Format(time.RFC3339Nano), orgID, keepPerApp)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
