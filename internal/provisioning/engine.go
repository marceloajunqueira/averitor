// Package provisioning executa a criação de um app em etapas visíveis, idempotentes e retomáveis.
package provisioning

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
)

// Tipos de execução e estados (data-model.md).
const (
	KindCreate = "create"

	StatePending = "pending"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// Env é o que cada etapa recebe.
type Env struct {
	OrgID    string
	App      *apps.App
	Version  *recipes.Version
	Area     *areas.Area
	Settings *settings.Settings
	// Outputs guarda a saída das etapas já concluídas, por nome.
	Outputs map[string]map[string]any
}

// StepFunc executa uma etapa; a saída volta para o banco (sem segredos) e serve às etapas seguintes.
type StepFunc func(ctx context.Context, env *Env) (map[string]any, error)

// Step é uma etapa nomeada.
type Step struct {
	Name string
	Run  StepFunc
}

// StepError permite que uma etapa escolha o código e os parâmetros mostrados ao admin.
type StepError struct {
	Reason string
	Params map[string]any
	Err    error
}

func (e *StepError) Error() string { return fmt.Sprintf("etapa falhou: %s: %v", e.Reason, e.Err) }
func (e *StepError) Unwrap() error { return e.Err }

// APIError traduz a falha para a API.
func (e *StepError) APIError() *apierr.Error {
	p := map[string]any{"reason": e.Reason}
	for k, v := range e.Params {
		p[k] = v
	}
	return apierr.New(422, apierr.CodeStepFailed, p)
}

// Fail cria um StepError.
func Fail(reason string, err error) *StepError { return &StepError{Reason: reason, Err: err} }

// Engine cria e executa as execuções de provisionamento.
type Engine struct {
	DB       *db.DB
	Apps     *apps.Repo
	Areas    *areas.Repo
	Recipes  *recipes.Repo
	Settings *settings.Service
	Alerts   *alerts.Service
	Log      *slog.Logger
	Workers  int
	Pipeline map[string][]Step
	// Queue é a fila compartilhada dos processos pesados; sem ela o motor usa uma própria com Workers execuções.
	Queue *jobs.Queue
	// StepTimeout limita cada etapa (padrão 15 min, o bastante para baixar a imagem do ambiente); sem limite, uma
	// chamada travada deixaria a execução em andamento para sempre.
	StepTimeout time.Duration
	// Tenants lista os tenants cujas execuções interrompidas voltam à fila na subida; vazio = banco único do contexto.
	Tenants func(ctx context.Context) []string

	once sync.Once
}

func (e *Engine) init() {
	e.once.Do(func() {
		if e.Log == nil {
			e.Log = slog.Default()
		}
		if e.Workers <= 0 {
			e.Workers = 2
		}
		if e.Queue == nil {
			e.Queue = &jobs.Queue{Limits: map[string]int{jobs.ClassProvision: e.Workers}}
		}
	})
}

// StepView e RunView são o que a API mostra.
type StepView struct {
	Seq       int            `json:"seq"`
	Name      string         `json:"name"`
	State     string         `json:"state"`
	ErrorCode string         `json:"errorCode,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
	Detail    string         `json:"detail,omitempty"`
	Attempts  int            `json:"attempts"`
}

type RunView struct {
	ID    string     `json:"id"`
	AppID string     `json:"appId"`
	Kind  string     `json:"kind"`
	State string     `json:"state"`
	Steps []StepView `json:"steps"`
}

// ErrRunNotFound é devolvido quando a execução ou o app não tem execução.
var ErrRunNotFound = errors.New("execução não encontrada")

// Start cria uma execução com todas as etapas pendentes e a enfileira.
func (e *Engine) Start(ctx context.Context, orgID, appID, kind string) (string, error) {
	e.init()
	steps, ok := e.Pipeline[kind]
	if !ok {
		return "", fmt.Errorf("execução do tipo %q não existe", kind)
	}
	runID := db.NewID()
	tx, err := e.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	now := db.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO provisioning_runs (id, org_id, app_id, kind, state, started_at) VALUES (?,?,?,?,?,?)`,
		runID, orgID, appID, kind, StatePending, now); err != nil {
		return "", err
	}
	for i, s := range steps {
		if _, err := tx.ExecContext(ctx, `INSERT INTO provisioning_steps (id, run_id, seq, name, state, updated_at) VALUES (?,?,?,?,?,?)`,
			db.NewID(), runID, i+1, s.Name, StatePending, now); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	e.event(ctx, runID, providers.TraceInfo, "", "execução criada e na fila")
	e.enqueue(orgID, appID, runID)
	return runID, nil
}

// enqueue põe a execução na fila de provisionamento (uma por app); só as execuções dentro do limite rodam ao mesmo tempo.
func (e *Engine) enqueue(orgID, appID, runID string) {
	e.Queue.SubmitFor(orgID, jobs.ClassProvision, appID, func(ctx context.Context) error {
		err := e.Process(ctx, runID)
		if err != nil && ctx.Err() == nil {
			e.Log.Error("provisionamento falhou", "run", runID, "err", err)
		}
		return err
	})
}

// Retry retoma a execução mais recente que falhou, a partir da etapa que falhou.
func (e *Engine) Retry(ctx context.Context, orgID, appID string) (string, error) {
	e.init()
	var runID, state string
	err := e.DB.Read.QueryRowContext(ctx,
		`SELECT id, state FROM provisioning_runs WHERE org_id=? AND app_id=? ORDER BY started_at DESC, rowid DESC LIMIT 1`, orgID, appID).Scan(&runID, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRunNotFound
	}
	if err != nil {
		return "", err
	}
	if state != StateFailed {
		return runID, nil // já em andamento ou concluída: nada a retomar
	}
	tx, err := e.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE provisioning_steps SET state=?, error_code='', error_message='', updated_at=? WHERE run_id=? AND state=?`,
		StatePending, db.Now(), runID, StateFailed); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE provisioning_runs SET state=?, finished_at=NULL WHERE id=?`, StatePending, runID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	e.event(ctx, runID, providers.TraceInfo, "", "nova tentativa pedida: retomando a partir da etapa que falhou")
	e.enqueue(orgID, appID, runID)
	return runID, nil
}

// Activity diz o que o app tem na fila de processos pesados (build, ligar ou desligar); nil se nada.
func (e *Engine) Activity(appID string) *jobs.Activity {
	e.init()
	return e.Queue.ActivityOf(appID)
}

// Run retoma as execuções interrompidas, libera a fila e bloqueia até ctx terminar. Com Tenants definido (multi-tenant), a
// retomada percorre os bancos de cada tenant; sem ele, usa o banco único do contexto.
func (e *Engine) Run(ctx context.Context) {
	e.init()
	ids := []string{""}
	if e.Tenants != nil {
		ids = e.Tenants(ctx)
	}
	for _, tenant := range ids {
		tctx := ctx
		if tenant != "" {
			tctx = orgctx.With(ctx, tenant)
		}
		e.resume(tctx)
	}
	e.Queue.Start(ctx)
	<-ctx.Done()
}

// resume põe de volta na fila as execuções pendentes ou em andamento do banco do contexto.
func (e *Engine) resume(ctx context.Context) {
	if _, err := e.DB.Write.ExecContext(ctx, `UPDATE provisioning_steps SET state='pending' WHERE state='running'`); err != nil {
		e.Log.Error("não foi possível retomar etapas interrompidas", "err", err)
	}
	rows, err := e.DB.Read.QueryContext(ctx, `SELECT id, org_id, app_id FROM provisioning_runs WHERE state IN ('pending','running') ORDER BY started_at`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, orgID, appID string
		if rows.Scan(&id, &orgID, &appID) == nil {
			e.enqueue(orgID, appID, id)
		}
	}
}

type stepRow struct {
	id, name, state string
	seq             int
}

// Process executa as etapas pendentes de uma execução, em ordem, e para na primeira falha.
func (e *Engine) Process(ctx context.Context, runID string) error {
	e.init()
	var orgID, appID, kind string
	if err := e.DB.Read.QueryRowContext(ctx, `SELECT org_id, app_id, kind FROM provisioning_runs WHERE id=?`, runID).Scan(&orgID, &appID, &kind); err != nil {
		return err
	}
	steps := e.Pipeline[kind]
	byName := map[string]Step{}
	for _, s := range steps {
		byName[s.Name] = s
	}
	if _, err := e.DB.Write.ExecContext(ctx, `UPDATE provisioning_runs SET state=? WHERE id=?`, StateRunning, runID); err != nil {
		return err
	}

	e.event(ctx, runID, providers.TraceInfo, "", "execução iniciada")
	app, err := e.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return e.finish(ctx, runID, StateFailed)
	}
	env := &Env{OrgID: orgID, App: app, Outputs: map[string]map[string]any{}}
	if env.Version, err = e.Recipes.GetVersion(ctx, app.RecipeVersionID); err != nil {
		return err
	}
	if env.Area, err = e.Areas.Get(ctx, orgID, app.AreaID); err != nil {
		return err
	}
	if env.Settings, err = e.Settings.Get(ctx, orgID); err != nil {
		return err
	}

	rows, err := e.DB.Read.QueryContext(ctx, `SELECT id, seq, name, state, output FROM provisioning_steps WHERE run_id=? ORDER BY seq`, runID)
	if err != nil {
		return err
	}
	var todo []stepRow
	for rows.Next() {
		var r stepRow
		var out string
		if err := rows.Scan(&r.id, &r.seq, &r.name, &r.state, &out); err != nil {
			rows.Close()
			return err
		}
		if r.state == StateDone {
			var m map[string]any
			_ = json.Unmarshal([]byte(out), &m)
			env.Outputs[r.name] = m
			continue
		}
		todo = append(todo, r)
	}
	rows.Close()

	for _, r := range todo {
		step, ok := byName[r.name]
		if !ok {
			continue
		}
		if _, err := e.DB.Write.ExecContext(ctx, `UPDATE provisioning_steps SET state=?, attempts=attempts+1, updated_at=? WHERE id=?`, StateRunning, db.Now(), r.id); err != nil {
			return err
		}
		e.Log.Info("etapa iniciada", "run", runID, "app", app.Name, "step", r.name)
		e.event(ctx, runID, providers.TraceInfo, r.name, "etapa iniciada")
		stepCtx, cancel := context.WithTimeout(ctx, e.stepTimeout())
		stepCtx = providers.WithTrace(stepCtx, func(level, msg string) { e.event(ctx, runID, level, r.name, msg) })
		began := time.Now()
		out, err := step.Run(stepCtx, env)
		timedOut := errors.Is(stepCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		cancel()
		if err != nil {
			if timedOut {
				err = Fail("step_timeout", fmt.Errorf("a etapa passou de %s: %w", e.stepTimeout(), err))
			}
			e.Log.Warn("etapa falhou", "run", runID, "app", app.Name, "step", r.name, "err", err)
			e.event(ctx, runID, providers.TraceError, r.name, "etapa falhou: "+failureText(err))
			e.recordFailure(ctx, env, r, err)
			return e.finish(ctx, runID, StateFailed)
		}
		e.Log.Info("etapa concluída", "run", runID, "app", app.Name, "step", r.name)
		e.event(ctx, runID, providers.TraceInfo, r.name, fmt.Sprintf("etapa concluída em %d ms", time.Since(began).Milliseconds()))
		raw, _ := json.Marshal(out)
		if _, err := e.DB.Write.ExecContext(ctx, `UPDATE provisioning_steps SET state=?, output=?, error_code='', error_message='', updated_at=? WHERE id=?`,
			StateDone, string(raw), db.Now(), r.id); err != nil {
			return err
		}
		env.Outputs[r.name] = out
	}
	return e.finish(ctx, runID, StateDone)
}

func (e *Engine) stepTimeout() time.Duration {
	if e.StepTimeout > 0 {
		return e.StepTimeout
	}
	return 15 * time.Minute
}

func (e *Engine) finish(ctx context.Context, runID, state string) error {
	if state == StateDone {
		e.event(ctx, runID, providers.TraceInfo, "", "execução concluída")
	} else {
		e.event(ctx, runID, providers.TraceError, "", "execução parou; corrija a causa e peça nova tentativa")
	}
	_, err := e.DB.Write.ExecContext(context.WithoutCancel(ctx), `UPDATE provisioning_runs SET state=?, finished_at=? WHERE id=?`, state, db.Now(), runID)
	return err
}

func (e *Engine) recordFailure(ctx context.Context, env *Env, r stepRow, err error) {
	code, params := apierr.CodeStepFailed, map[string]any{}
	var coded apierr.Coded
	if errors.As(err, &coded) {
		ae := coded.APIError()
		code, params = ae.Code, ae.Params
	}
	if params == nil {
		params = map[string]any{}
	}
	params["step"] = r.name
	raw, _ := json.Marshal(params)
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	bg := context.WithoutCancel(ctx)
	_, _ = e.DB.Write.ExecContext(bg, `UPDATE provisioning_steps SET state=?, error_code=?, error_message=?, output=?, updated_at=? WHERE id=?`,
		StateFailed, code, msg, string(raw), db.Now(), r.id)
	if providers.CodeOf(err) != "" && e.Alerts != nil {
		_ = e.Alerts.Create(bg, alerts.Alert{
			OrgID: env.OrgID, Kind: alerts.KindProviderError, AppID: env.App.ID, Severity: alerts.SeverityHigh,
			MessageKey: "alert.provider_error", Params: map[string]any{"app": env.App.Name, "step": r.name, "code": providers.CodeOf(err)},
		})
	}
}

// Get devolve uma execução com suas etapas.
func (e *Engine) Get(ctx context.Context, orgID, runID string) (*RunView, error) {
	return e.view(ctx, `SELECT id, app_id, kind, state FROM provisioning_runs WHERE id=? AND org_id=?`, runID, orgID)
}

// LatestForApp devolve a execução mais recente do app, ou ErrRunNotFound.
func (e *Engine) LatestForApp(ctx context.Context, orgID, appID string) (*RunView, error) {
	return e.view(ctx, `SELECT id, app_id, kind, state FROM provisioning_runs WHERE app_id=? AND org_id=? ORDER BY started_at DESC, rowid DESC LIMIT 1`, appID, orgID)
}

func (e *Engine) view(ctx context.Context, q string, args ...any) (*RunView, error) {
	var v RunView
	if err := e.DB.Read.QueryRowContext(ctx, q, args...).Scan(&v.ID, &v.AppID, &v.Kind, &v.State); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrRunNotFound
		}
		return nil, err
	}
	rows, err := e.DB.Read.QueryContext(ctx, `SELECT seq, name, state, error_code, error_message, attempts, output FROM provisioning_steps WHERE run_id=? ORDER BY seq`, v.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	v.Steps = []StepView{}
	for rows.Next() {
		var s StepView
		var out string
		if err := rows.Scan(&s.Seq, &s.Name, &s.State, &s.ErrorCode, &s.Detail, &s.Attempts, &out); err != nil {
			return nil, err
		}
		if s.State == StateFailed {
			_ = json.Unmarshal([]byte(out), &s.Params)
		}
		v.Steps = append(v.Steps, s)
	}
	return &v, rows.Err()
}

const maxEventText = 4000

// failureText descreve o erro para o registro: o texto completo e, se houver, o motivo e os parâmetros da etapa.
func failureText(err error) string {
	var se *StepError
	text := err.Error()
	if errors.As(err, &se) && se.Reason != "" {
		text += " [motivo: " + se.Reason + "]"
	}
	return text
}

// event grava uma linha no registro detalhado da execução; falha ao gravar não interrompe o provisionamento.
func (e *Engine) event(ctx context.Context, runID, level, step, msg string) {
	msg = providers.Redact(msg)
	if len(msg) > maxEventText {
		msg = msg[:maxEventText] + "…"
	}
	_, _ = e.DB.Write.ExecContext(context.WithoutCancel(ctx),
		`INSERT INTO provisioning_events (id, run_id, at, level, step, message) VALUES (?,?,?,?,?,?)`,
		db.NewID(), runID, db.Now(), level, step, msg)
}

// EventView é uma linha do registro detalhado.
type EventView struct {
	At      string `json:"at"`
	Level   string `json:"level"`
	Step    string `json:"step,omitempty"`
	Message string `json:"message"`
}

// maxEventsShown limita o que a API devolve de uma execução.
const maxEventsShown = 5000

// Events devolve o registro detalhado da execução, em ordem.
func (e *Engine) Events(ctx context.Context, runID string) ([]EventView, error) {
	rows, err := e.DB.Read.QueryContext(ctx,
		`SELECT at, level, step, message FROM provisioning_events WHERE run_id=? ORDER BY rowid LIMIT ?`, runID, maxEventsShown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventView{}
	for rows.Next() {
		var v EventView
		if err := rows.Scan(&v.At, &v.Level, &v.Step, &v.Message); err != nil {
			return nil, err
		}
		v.Message = providers.Redact(v.Message) // eventos gravados antes de uma regra nova de mascaramento
		out = append(out, v)
	}
	return out, rows.Err()
}
