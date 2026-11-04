package publications

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/settings"
)

// Service coordena as publicações de um app: abre a tentativa, acompanha o destino até o resultado e responde às consultas
// do portal (resumo, histórico e logs).
type Service struct {
	Repo     *Repo
	Targets  *Resolver
	Apps     *apps.Repo
	Audit    *audit.Recorder
	Alerts   *alerts.Service
	Settings *settings.Service
	// SecretValues devolve os valores abertos dos segredos do app, para mascarar logs.
	SecretValues func(ctx context.Context, appID string) ([]string, error)
	// Preflight (opcional) recusa publicar enquanto faltam variáveis obrigatórias; devolve o erro a mostrar.
	Preflight func(ctx context.Context, appID string) error
	// VolumeGate (opcional) recusa publicar e reiniciar quando os dados do app passaram do limite de volumes (spec 007).
	VolumeGate VolumeGate
	// OnFinished (opcional) roda depois que o resultado foi gravado; o ambiente de edição o usa para sincronizar o
	// arquivo com o último erro de publicação.
	OnFinished func(ctx context.Context, p Publication, res Result)
	// Poll e Timeout: de quanto em quanto tempo consulta o destino (padrão 5 s) e quanto espera (padrão 10 min).
	Poll    time.Duration
	Timeout time.Duration
	// RestartWait: quanto espera uma publicação do tipo reinício aparecer no destino antes de dá-la por concluída (padrão 90 s).
	RestartWait time.Duration
	// Ctx é o contexto do servidor: o acompanhamento continua depois da resposta HTTP.
	Ctx context.Context
	Log *slog.Logger
	Now func() time.Time
}

// VolumeGate é consultado antes de ligar, reiniciar ou republicar um app pelo Averitor (pubbackup.Service o implementa); o erro devolvido
// vira 422 para a pessoa. Parar o app nunca passa por ele.
type VolumeGate interface {
	Check(ctx context.Context, appID string) error
}

func (s *Service) gate(ctx context.Context, appID string) error {
	if s.VolumeGate == nil {
		return nil
	}
	return s.VolumeGate.Check(ctx, appID)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) poll() time.Duration {
	if s.Poll > 0 {
		return s.Poll
	}
	return 5 * time.Second
}

func (s *Service) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 10 * time.Minute
}

func (s *Service) restartWait() time.Duration {
	if s.RestartWait > 0 {
		return s.RestartWait
	}
	return 90 * time.Second
}

// ctxFor é o contexto do servidor com o tenant da publicação: o acompanhamento em segundo plano acessa o banco dele.
func (s *Service) ctxFor(orgID string) context.Context {
	base := context.Background()
	if s.Ctx != nil {
		base = s.Ctx
	}
	return orgctx.With(base, orgID)
}

func (s *Service) logWarn(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}

// Begin abre uma publicação em estado queued. replace deixa a mais recente prevalecer sobre uma em andamento (push);
// sem ele, devolve ErrInProgress.
func (s *Service) Begin(ctx context.Context, p Publication, replace bool) (*Publication, error) {
	if err := s.Repo.Create(ctx, &p, replace); err != nil {
		return nil, err
	}
	_ = s.Apps.SetPublicationInProgress(ctx, p.AppID, StateQueued)
	if s.Audit != nil {
		action := "publication.start"
		switch p.Source {
		case SourceRestart:
			action = "publication.restart"
		case SourceRollback:
			action = "publication.rollback"
		case SourceUnpin:
			action = "publication.unpin"
		}
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: p.OrgID, ActorID: p.CreatedBy, Action: action, TargetType: "app", TargetID: p.AppID,
			Details: map[string]any{"source": p.Source, "publicationId": p.ID, "commit": shortSHA(p.CommitSHA)}})
	}
	return &p, nil
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// Fail encerra a publicação como falha, com a mensagem como trecho do log (sem segredos).
func (s *Service) Fail(ctx context.Context, p *Publication, stage, message string) {
	t, _ := s.Targets.Resolve(ctx, p.OrgID, p.AppID)
	masked := s.mask(ctx, p.AppID, message)
	s.finish(ctx, t, p, Result{State: StateFailed, FailedStage: stage, LogTail: masked})
}

// Start acompanha a publicação em segundo plano até o resultado. restartOnly vale para reinício e aplicação de variáveis:
// se o destino não abrir uma publicação, o reinício é dado por concluído.
func (s *Service) Start(t *Target, p *Publication, restartOnly bool) {
	bg := s.ctxFor(p.OrgID)
	go func() {
		if err := s.Track(bg, t, p.ID, restartOnly); err != nil && bg.Err() == nil {
			s.logWarn("acompanhamento da publicação terminou com erro", "app", p.AppID, "publication", p.ID, "err", err)
		}
	}()
}

// Track consulta o destino até a publicação terminar e grava etapas, resultado e trecho do log. Bloqueia: use Start.
func (s *Service) Track(ctx context.Context, t *Target, pubID string, restartOnly bool) error {
	if _, err := s.Repo.Get(ctx, t.App.ID, pubID); err != nil {
		return err
	}
	started := s.now()
	since := started.Add(-30 * time.Second) // folga entre o relógio do destino e o do Averitor
	deadline := started.Add(s.timeout())
	for {
		cur, err := s.Repo.Get(ctx, t.App.ID, pubID)
		if err != nil {
			return err
		}
		if cur.Final() {
			return nil // substituída por uma mais recente
		}
		deps, err := t.Publisher.ListDeployments(ctx, t.Remote, 5)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.logWarn("não foi possível consultar as publicações do destino", "app", t.App.ID, "err", err)
		} else if dep := pickDeployment(deps, cur.RemoteRef, since); dep != nil {
			if err := s.Repo.SetRemote(ctx, pubID, dep.Ref, dep.Commit); err != nil {
				return err
			}
			if dep.State == "queued" {
				_ = s.Repo.SetStage(ctx, pubID, "queued")
			} else if dep.State == "running" {
				stage := dep.Stage
				if stage == "" || stage == providers.StageQueued {
					stage = providers.StageBuilding
				}
				_ = s.Repo.SetStage(ctx, pubID, stage)
				_ = s.Apps.SetPublicationInProgress(ctx, t.App.ID, StateRunning)
			} else {
				return s.conclude(ctx, t, cur, dep)
			}
		} else if restartOnly && s.now().Sub(started) >= s.restartWait() {
			s.finish(ctx, t, cur, Result{State: StateSuccess})
			return nil
		}
		if s.now().After(deadline) {
			s.finish(ctx, t, cur, Result{State: StateFailed, FailedStage: cur.Stage, LogTail: "A publicação não terminou a tempo."})
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.poll()):
		}
	}
}

// pickDeployment escolhe a publicação do destino que corresponde à tentativa: a de mesmo identificador, se já conhecido,
// ou a mais recente iniciada depois de since.
func pickDeployment(deps []providers.Deployment, ref string, since time.Time) *providers.Deployment {
	for i := range deps {
		d := &deps[i]
		if ref != "" {
			if d.Ref == ref {
				return d
			}
			continue
		}
		if d.StartedAt.IsZero() || !d.StartedAt.Before(since) {
			return d
		}
	}
	return nil
}

func (s *Service) conclude(ctx context.Context, t *Target, cur *Publication, dep *providers.Deployment) error {
	res := Result{State: StateSuccess}
	switch dep.State {
	case "failed":
		res = Result{State: StateFailed, FailedStage: dep.FailedStage}
		if res.FailedStage == "" {
			res.FailedStage = cur.Stage
		}
	case "cancelled":
		res = Result{State: StateCancelled}
	}
	if t.Publisher.Capabilities().DeploymentLog {
		if text, _, _, err := t.Publisher.DeploymentLog(ctx, t.Remote, dep.Ref, 0); err == nil {
			res.LogTail, res.LogTruncated = s.tail(ctx, cur.OrgID, s.mask(ctx, cur.AppID, text))
		}
	}
	s.finish(ctx, t, cur, res)
	return nil
}

// tail guarda só o final do log (até publicationLogMaxKB) e diz se o início foi cortado.
func (s *Service) tail(ctx context.Context, orgID, text string) (string, bool) {
	maxKB := settings.Defaults().PublicationLogMaxKB
	if s.Settings != nil {
		if st, err := s.Settings.Get(ctx, orgID); err == nil {
			maxKB = st.PublicationLogMaxKB
		}
	}
	max := maxKB << 10
	if len(text) <= max {
		return text, false
	}
	cut := text[len(text)-max:]
	if i := strings.IndexByte(cut, '\n'); i >= 0 && i < len(cut)-1 {
		cut = cut[i+1:]
	}
	return cut, true
}

func (s *Service) mask(ctx context.Context, appID, text string) string {
	var values []string
	if s.SecretValues != nil {
		values, _ = s.SecretValues(ctx, appID)
	}
	return NewMasker(values).Mask(text)
}

// finish grava o resultado e dispara alerta, auditoria e o status do app.
func (s *Service) finish(ctx context.Context, t *Target, p *Publication, res Result) {
	if res.LogTail != "" && !res.LogTruncated {
		res.LogTail, res.LogTruncated = s.tail(ctx, p.OrgID, res.LogTail)
	}
	if err := s.Repo.Finish(ctx, p.ID, res); err != nil {
		s.logWarn("não foi possível gravar o resultado da publicação", "publication", p.ID, "err", err)
		return
	}
	switch res.State {
	case StateSuccess:
		_ = s.Apps.SetPublication(ctx, p.AppID, "success")
	case StateFailed:
		_ = s.Apps.SetPublication(ctx, p.AppID, "failed")
	}
	appName := p.AppID
	if t != nil && t.App != nil {
		appName = t.App.Name
	}
	if res.State == StateFailed && s.Alerts != nil {
		_ = s.Alerts.Create(ctx, alerts.Alert{OrgID: p.OrgID, Kind: alerts.KindPublicationFailed, AppID: p.AppID, Severity: alerts.SeverityHigh,
			MessageKey: "alert.publication_failed", Params: map[string]any{"app": appName, "stage": res.FailedStage}})
	}
	if s.Audit != nil && res.State != StateCancelled {
		started, _ := time.Parse(time.RFC3339Nano, p.StartedAt)
		details := map[string]any{"publicationId": p.ID, "result": res.State, "source": p.Source, "durationMs": s.now().Sub(started).Milliseconds()}
		if res.FailedStage != "" {
			details["failedStage"] = res.FailedStage
		}
		if p.PushID != "" {
			details["pushId"] = p.PushID
		}
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: p.OrgID, ActorID: p.CreatedBy, Action: "publication.finished", TargetType: "app", TargetID: p.AppID, Details: details})
	}
	if s.OnFinished != nil && res.State != StateCancelled {
		s.OnFinished(ctx, *p, res)
	}
}

// Estados simples da publicação, vistos por qualquer pessoa com acesso ao app.
const (
	SummaryLive       = "live"
	SummaryPublishing = "publishing"
	SummaryFailed     = "failed"
	SummaryNone       = "none"
)

// Summary é o resumo da publicação de um app.
type Summary struct {
	State  string
	Latest *Publication
	Active *Publication
}

// SimpleState devolve o estado simples (live, publishing, failed ou none) a partir das publicações do app ou, para apps
// sem registros (anteriores à gestão pelo portal), do último status gravado no app.
func (s *Service) SimpleState(ctx context.Context, app *apps.App) (Summary, error) {
	var sum Summary
	var err error
	if sum.Latest, err = s.Repo.Latest(ctx, app.ID); err != nil {
		return sum, err
	}
	if sum.Active, err = s.Repo.Active(ctx, app.ID); err != nil {
		return sum, err
	}
	switch {
	case sum.Latest == nil:
		switch app.LastPublicationStatus {
		case "success":
			sum.State = SummaryLive
		case "failed":
			sum.State = SummaryFailed
		case "running", "queued":
			sum.State = SummaryPublishing
		default:
			sum.State = SummaryNone
		}
	case sum.Latest.State == StateQueued || sum.Latest.State == StateRunning:
		sum.State = SummaryPublishing
	case sum.Latest.State == StateFailed:
		sum.State = SummaryFailed
	case sum.Active != nil:
		sum.State = SummaryLive
	default:
		sum.State = SummaryNone
	}
	return sum, nil
}

// List devolve o histórico de publicações do app.
func (s *Service) List(ctx context.Context, appID string, limit int) ([]Publication, error) {
	return s.Repo.List(ctx, appID, limit)
}

// LogPage é um trecho do log de uma publicação.
type LogPage struct {
	Text      string
	Next      int
	Done      bool
	Truncated bool
	Source    string // live ou stored
}

// ErrNoLog indica que o destino não oferece o log da publicação e nada foi guardado.
var ErrNoLog = errors.New("log indisponível")

// ReadLog devolve o log da publicação a partir de offset (bytes), ao vivo no destino ou, se ele já não tem, o trecho guardado.
func (s *Service) ReadLog(ctx context.Context, orgID, appID, pubID string, offset int) (*LogPage, error) {
	p, err := s.Repo.Get(ctx, appID, pubID)
	if err != nil {
		return nil, err
	}
	t, terr := s.Targets.Resolve(ctx, orgID, appID)
	if terr == nil && p.RemoteRef != "" && t.Publisher.Capabilities().DeploymentLog {
		text, next, done, err := t.Publisher.DeploymentLog(ctx, t.Remote, p.RemoteRef, offset)
		if err == nil {
			return &LogPage{Text: s.mask(ctx, appID, text), Next: next, Done: done || p.Final(), Source: "live"}, nil
		}
		if providers.CodeOf(err) != providers.CodeNotFound && !p.Final() {
			return nil, err
		}
	}
	if p.LogTail == "" {
		if !p.Final() {
			return &LogPage{Next: offset, Source: "live"}, nil
		}
		return nil, ErrNoLog
	}
	text := p.LogTail
	if offset < 0 || offset > len(text) {
		offset = len(text)
	}
	return &LogPage{Text: text[offset:], Next: len(text), Done: true, Truncated: p.LogTruncated, Source: "stored"}, nil
}

// Erros das ações de publicação.
var (
	ErrPinned          = errors.New("o app está com uma versão fixada")
	ErrNotRollbackable = errors.New("só dá para voltar a uma publicação que deu certo")
)

// ErrCapability indica que o destino de publicação não oferece o recurso.
var ErrCapability = errors.New("o destino de publicação não oferece este recurso")

// AppLog devolve as últimas linhas de saída do app em execução (com a máscara de segredos).
func (s *Service) AppLog(ctx context.Context, orgID, appID string, lines int) (string, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return "", err
	}
	if !t.Publisher.Capabilities().AppLogs {
		return "", ErrCapability
	}
	text, err := t.Publisher.AppLog(ctx, t.Remote, lines)
	if err != nil {
		if providers.CodeOf(err) == providers.CodeNotFound {
			return "", ErrCapability
		}
		return "", err
	}
	return s.mask(ctx, appID, text), nil
}
