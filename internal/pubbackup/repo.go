package pubbackup

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Cobertura de um app publicado (data-model.md): o que o backup protege.
const (
	CoverageFull      = "full"      // volumes e variáveis
	CoverageOnlyEnv   = "only_env"  // só variáveis (destino em outro servidor, acima do limite, sem volumes legíveis)
	CoverageNone      = "none"      // nada (backup desligado ou destino sem suporte)
	CoverageUnmanaged = "unmanaged" // publicado fora do Averitor
)

// Motivos da cobertura.
const (
	ReasonNone              = ""
	ReasonNotFoundHere      = "not_found_here" // o app não está neste servidor
	ReasonOverLimit         = "over_limit"
	ReasonNoVolumesAccess   = "no_volumes_access"
	ReasonDisabled          = "disabled"
	ReasonPublisherNoSuport = "publisher_unsupported"
)

// Operações em andamento (State.BusyOp).
const (
	OpBackup  = "backup"
	OpRestore = "restore"
)

// Tipos de execução (published_backup_runs.kind).
const (
	KindAuto       = "auto"
	KindManual     = "manual"
	KindPreRestore = "pre-restore" // cópia de segurança feita logo antes de restaurar
	KindRestore    = "restore"
)

// Situação de uma execução.
const (
	RunRunning = "running"
	RunOK      = "ok"
	RunFailed  = "failed"
)

// RunRetention é por quanto tempo o histórico de execuções fica consultável (FR-010).
const RunRetention = 90 * 24 * time.Hour

// AppSettings é a configuração de backup de um app publicado. Sem linha, vale o padrão: backup ligado e limite do tenant/instalação.
type AppSettings struct {
	AppID      string
	Enabled    bool
	LimitBytes *int64 // exceção do limite de volumes por app; nil = vale o do tenant ou o padrão
}

// State é a situação atual de um app publicado (published_backup_state).
type State struct {
	AppID            string
	Coverage         string
	CoverageReason   string
	LastOKAt         string
	LastError        string
	LastErrorAt      string
	VolumesBytes     *int64
	MeasuredAt       string
	BusyOp           string
	Monitoring       string // ok ou unavailable
	MonitoringReason string
	AppState         string // running, stopped ou unknown
}

// Run é uma linha do histórico de execuções.
type Run struct {
	ID          string `json:"id"`
	AppID       string `json:"appId"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
	Bytes       int64  `json:"bytes"`
	Destination string `json:"destination"`
	Error       string `json:"error,omitempty"`
}

// Repo guarda a configuração, a situação e o histórico dos backups de apps publicados no banco do tenant.
type Repo struct{ DB *db.DB }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Settings devolve a configuração do app (padrão quando não há linha).
func (r *Repo) Settings(ctx context.Context, appID string) (AppSettings, error) {
	out := AppSettings{AppID: appID, Enabled: true}
	var enabled int
	var limit sql.NullInt64
	err := r.DB.Read.QueryRowContext(ctx, `SELECT enabled, limit_bytes FROM published_backup_settings WHERE app_id = ?`, appID).Scan(&enabled, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Enabled = enabled == 1
	if limit.Valid {
		v := limit.Int64
		out.LimitBytes = &v
	}
	return out, nil
}

// SetEnabled liga ou desliga o backup do app.
func (r *Repo) SetEnabled(ctx context.Context, appID string, enabled bool) error {
	_, err := r.DB.Write.ExecContext(ctx,
		`INSERT INTO published_backup_settings (app_id, enabled, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(app_id) DO UPDATE SET enabled = excluded.enabled, updated_at = excluded.updated_at`, appID, b2i(enabled), db.Now())
	return err
}

// SetLimit grava (ou, com nil, remove) a exceção do limite de volumes do app.
func (r *Repo) SetLimit(ctx context.Context, appID string, limit *int64) error {
	var v any
	if limit != nil {
		v = *limit
	}
	_, err := r.DB.Write.ExecContext(ctx,
		`INSERT INTO published_backup_settings (app_id, enabled, limit_bytes, updated_at) VALUES (?, 1, ?, ?)
		 ON CONFLICT(app_id) DO UPDATE SET limit_bytes = excluded.limit_bytes, updated_at = excluded.updated_at`, appID, v, db.Now())
	return err
}

const stateCols = `app_id, coverage, coverage_reason, COALESCE(last_ok_at, ''), last_error, COALESCE(last_error_at, ''), volumes_bytes,
	COALESCE(measured_at, ''), busy_op, monitoring, monitoring_reason, state`

func scanState(row interface{ Scan(...any) error }) (State, error) {
	var s State
	var vb sql.NullInt64
	err := row.Scan(&s.AppID, &s.Coverage, &s.CoverageReason, &s.LastOKAt, &s.LastError, &s.LastErrorAt, &vb, &s.MeasuredAt, &s.BusyOp, &s.Monitoring, &s.MonitoringReason, &s.AppState)
	if vb.Valid {
		v := vb.Int64
		s.VolumesBytes = &v
	}
	return s, err
}

func defaultState(appID string) State {
	return State{AppID: appID, Coverage: CoverageNone, Monitoring: "unavailable", AppState: "unknown"}
}

// State devolve a situação do app (a inicial quando ainda não há linha).
func (r *Repo) State(ctx context.Context, appID string) (State, error) {
	s, err := scanState(r.DB.Read.QueryRowContext(ctx, `SELECT `+stateCols+` FROM published_backup_state WHERE app_id = ?`, appID))
	if errors.Is(err, sql.ErrNoRows) {
		return defaultState(appID), nil
	}
	return s, err
}

// States devolve a situação de todos os apps que têm linha, por id do app.
func (r *Repo) States(ctx context.Context) (map[string]State, error) {
	rows, err := r.DB.Read.QueryContext(ctx, `SELECT `+stateCols+` FROM published_backup_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]State{}
	for rows.Next() {
		s, err := scanState(rows)
		if err != nil {
			return nil, err
		}
		out[s.AppID] = s
	}
	return out, rows.Err()
}

// SaveState grava a situação do app (inclui o carimbo de atualização).
func (r *Repo) SaveState(ctx context.Context, s State) error {
	var vb any
	if s.VolumesBytes != nil {
		vb = *s.VolumesBytes
	}
	null := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	if s.Coverage == "" {
		s.Coverage = CoverageNone
	}
	if s.Monitoring == "" {
		s.Monitoring = "unavailable"
	}
	if s.AppState == "" {
		s.AppState = "unknown"
	}
	_, err := r.DB.Write.ExecContext(ctx,
		`INSERT INTO published_backup_state (app_id, coverage, coverage_reason, last_ok_at, last_error, last_error_at, volumes_bytes, measured_at, busy_op, monitoring, monitoring_reason, state, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(app_id) DO UPDATE SET coverage = excluded.coverage, coverage_reason = excluded.coverage_reason, last_ok_at = excluded.last_ok_at,
		   last_error = excluded.last_error, last_error_at = excluded.last_error_at, volumes_bytes = excluded.volumes_bytes, measured_at = excluded.measured_at,
		   busy_op = excluded.busy_op, monitoring = excluded.monitoring, monitoring_reason = excluded.monitoring_reason, state = excluded.state, updated_at = excluded.updated_at`,
		s.AppID, s.Coverage, s.CoverageReason, null(s.LastOKAt), s.LastError, null(s.LastErrorAt), vb, null(s.MeasuredAt), s.BusyOp, s.Monitoring, s.MonitoringReason, s.AppState, db.Now())
	return err
}

// UpdateState lê a situação, deixa fn alterá-la e grava (sem concorrência entre duas alterações do mesmo app porque o banco tem uma única
// conexão de escrita e as alterações são curtas).
func (r *Repo) UpdateState(ctx context.Context, appID string, fn func(*State)) error {
	s, err := r.State(ctx, appID)
	if err != nil {
		return err
	}
	fn(&s)
	return r.SaveState(ctx, s)
}

// ResetBusy limpa as operações que ficaram "em andamento" por uma queda do Averitor e as registra como falha com nova tentativa no próximo
// ciclo. Devolve quantos apps foram corrigidos.
func (r *Repo) ResetBusy(ctx context.Context) (int, error) {
	now := db.Now()
	res, err := r.DB.Write.ExecContext(ctx,
		`UPDATE published_backup_state SET busy_op = '', last_error = 'interrompido', last_error_at = ?, updated_at = ? WHERE busy_op != ''`, now, now)
	if err != nil {
		return 0, err
	}
	if _, err := r.DB.Write.ExecContext(ctx,
		`UPDATE published_backup_runs SET status = 'failed', finished_at = ?, error = 'interrompido' WHERE status = 'running'`, now); err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// StartRun abre uma linha do histórico e devolve o id.
func (r *Repo) StartRun(ctx context.Context, appID, kind, destination string) (string, error) {
	id := db.NewID()
	_, err := r.DB.Write.ExecContext(ctx,
		`INSERT INTO published_backup_runs (id, app_id, kind, status, started_at, destination) VALUES (?, ?, ?, 'running', ?, ?)`,
		id, appID, kind, db.Now(), destination)
	return id, err
}

// FinishRun fecha a linha do histórico: failed quando errMsg não é vazio.
func (r *Repo) FinishRun(ctx context.Context, id string, bytes int64, errMsg string) error {
	status := RunOK
	if errMsg != "" {
		status = RunFailed
	}
	_, err := r.DB.Write.ExecContext(ctx,
		`UPDATE published_backup_runs SET status = ?, finished_at = ?, bytes = ?, error = ? WHERE id = ?`, status, db.Now(), bytes, errMsg, id)
	return err
}

// Runs devolve o histórico do app, do mais recente ao mais antigo.
func (r *Repo) Runs(ctx context.Context, appID string, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.DB.Read.QueryContext(ctx,
		`SELECT id, app_id, kind, status, started_at, COALESCE(finished_at, ''), bytes, destination, error
		 FROM published_backup_runs WHERE app_id = ? ORDER BY started_at DESC, rowid DESC LIMIT ?`, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var x Run
		if err := rows.Scan(&x.ID, &x.AppID, &x.Kind, &x.Status, &x.StartedAt, &x.FinishedAt, &x.Bytes, &x.Destination, &x.Error); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// PruneRuns apaga o histórico mais antigo que RunRetention.
func (r *Repo) PruneRuns(ctx context.Context, now time.Time) error {
	_, err := r.DB.Write.ExecContext(ctx, `DELETE FROM published_backup_runs WHERE started_at < ?`, now.Add(-RunRetention).UTC().Format(time.RFC3339Nano))
	return err
}

// ManagedApp é um app com publicação gerenciada pelo Averitor (tem aplicação criada no destino).
type ManagedApp struct{ ID, Name, AreaID string }

// ListManaged devolve os apps da organização cuja publicação é gerenciada pelo Averitor (publisher_ref com o uuid da aplicação).
func (r *Repo) ListManaged(ctx context.Context, orgID string) ([]ManagedApp, error) {
	rows, err := r.DB.Read.QueryContext(ctx,
		`SELECT id, name, area_id FROM apps WHERE org_id = ? AND COALESCE(CASE WHEN json_valid(publisher_ref) THEN json_extract(publisher_ref, '$.appUuid') END, '') != '' ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ManagedApp
	for rows.Next() {
		var a ManagedApp
		if err := rows.Scan(&a.ID, &a.Name, &a.AreaID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IsManaged diz se o app tem publicação gerenciada pelo Averitor.
func (r *Repo) IsManaged(ctx context.Context, appID string) (bool, error) {
	var n int
	err := r.DB.Read.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM apps WHERE id = ? AND COALESCE(CASE WHEN json_valid(publisher_ref) THEN json_extract(publisher_ref, '$.appUuid') END, '') != ''`, appID).Scan(&n)
	return n > 0, err
}

// OrgOf devolve a organização do app (o banco já é o do tenant do contexto); ErrNoApp se o app não existe.
func (r *Repo) OrgOf(ctx context.Context, appID string) (string, error) {
	var org string
	err := r.DB.Read.QueryRowContext(ctx, `SELECT org_id FROM apps WHERE id = ?`, appID).Scan(&org)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return org, err
}

// AllSettings devolve a configuração de todos os apps que têm linha, por id do app.
func (r *Repo) AllSettings(ctx context.Context) (map[string]AppSettings, error) {
	rows, err := r.DB.Read.QueryContext(ctx, `SELECT app_id, enabled, limit_bytes FROM published_backup_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AppSettings{}
	for rows.Next() {
		var s AppSettings
		var enabled int
		var limit sql.NullInt64
		if err := rows.Scan(&s.AppID, &enabled, &limit); err != nil {
			return nil, err
		}
		s.Enabled = enabled == 1
		if limit.Valid {
			v := limit.Int64
			s.LimitBytes = &v
		}
		out[s.AppID] = s
	}
	return out, rows.Err()
}

// ListUnpublished devolve os apps da organização cuja Receita tem destino de publicação mas que não têm publicação gerenciada pelo Averitor
// (publicados por fora, ou ainda sem publicação): aparecem na tela como sem cobertura (FR-013).
func (r *Repo) ListUnpublished(ctx context.Context, orgID string) ([]ManagedApp, error) {
	rows, err := r.DB.Read.QueryContext(ctx,
		`SELECT a.id, a.name, a.area_id FROM apps a JOIN recipe_versions v ON v.id = a.recipe_version_id
		 WHERE a.org_id = ? AND COALESCE(CASE WHEN json_valid(a.publisher_ref) THEN json_extract(a.publisher_ref, '$.appUuid') END, '') = '' AND COALESCE(v.publisher_connection_id, '') != ''
		 ORDER BY a.name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ManagedApp
	for rows.Next() {
		var a ManagedApp
		if err := rows.Scan(&a.ID, &a.Name, &a.AreaID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
