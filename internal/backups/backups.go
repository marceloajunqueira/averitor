// Package backups guarda cópias compactadas (tar.gz) da pasta de dados de cada app, para o admin desfazer estragos.
// O backup automático roda uma vez por dia, de madrugada, e as cópias mais velhas que o prazo configurado são apagadas.
package backups

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/settings"
)

// Tipos de backup, gravados no nome do arquivo.
const (
	KindAuto       = "auto"
	KindManual     = "manual"
	KindPreRestore = "pre-restore" // cópia de segurança feita logo antes de restaurar outra
)

// Operações em andamento (Listing.Busy).
const (
	OpBackup  = "backup"
	OpRestore = "restore"
)

const (
	stampLayout = "20060102T150405Z"
	staleTmp    = 24 * time.Hour
)

var nameRe = regexp.MustCompile(`^(\d{8}T\d{6}Z)-(auto|manual|pre-restore)\.tar\.gz$`)

var (
	ErrNotFound = &codedError{http.StatusNotFound, apierr.CodeNotFound, "backup não encontrado"}
	ErrBusy     = &codedError{http.StatusConflict, "backup.busy", "já há um backup ou restauração em andamento neste app"}
)

type codedError struct {
	status int
	code   string
	msg    string
}

func (e *codedError) Error() string           { return e.msg }
func (e *codedError) APIError() *apierr.Error { return apierr.New(e.status, e.code, nil) }

// Info descreve um backup guardado.
type Info struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"createdAt"`
	SizeBytes int64  `json:"sizeBytes"`
}

// Listing é a resposta da listagem: os backups, do mais novo ao mais velho, e a operação em andamento (se houver).
type Listing struct {
	AppName string `json:"appName"`
	Backups []Info `json:"backups"`
	Busy    string `json:"busy"`
}

// Runtime é a parte do cliente Docker que o serviço usa (docker.Client a implementa).
type Runtime interface {
	BackupDataDir(ctx context.Context, appID, name string) error
	RestoreDataDir(ctx context.Context, appID, name string) error
	// ListBackups, StatBackup, RemoveBackup e RemoveAllBackups agem no host onde o ambiente vive (spec 005): os backups ficam nele.
	ListBackups(ctx context.Context, appID string) ([]docker.BackupFile, error)
	StatBackup(ctx context.Context, appID, name string) (docker.BackupFile, error)
	RemoveBackup(ctx context.Context, appID, name string) error
	RemoveAllBackups(ctx context.Context, appID string) error
}

// Stopper desliga o ambiente e roda fn com ele desligado e travado (workspaces.Service).
type Stopper interface {
	WithStopped(ctx context.Context, orgID, actorID, appID, reason string, fn func(ctx context.Context) error) error
}

// Service cria, lista, restaura e apaga os backups.
type Service struct {
	Runtime  Runtime
	Stopper  Stopper
	Apps     *apps.Repo
	Settings *settings.Service
	Alerts   *alerts.Service
	Audit    *audit.Recorder
	DB       *db.DB
	Log      *slog.Logger
	// Ctx é o contexto do processo: backup e restauração manuais seguem depois que a requisição termina.
	Ctx context.Context
	Now func() time.Time

	mu   sync.Mutex
	busy map[string]string // appID -> operação em andamento
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// baseCtx é o contexto do servidor com o tenant do app: o trabalho em segundo plano acessa o banco dele.
func (s *Service) baseCtx(orgID string) context.Context {
	base := context.Background()
	if s.Ctx != nil {
		base = s.Ctx
	}
	return orgctx.With(base, orgID)
}

func (s *Service) begin(appID, op string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.busy[appID]; ok {
		return false
	}
	if s.busy == nil {
		s.busy = map[string]string{}
	}
	s.busy[appID] = op
	return true
}

func (s *Service) end(appID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, appID)
}

// Busy diz se há backup ou restauração do app em andamento.
func (s *Service) Busy(appID string) bool { return s.busyOp(appID) != "" }

func (s *Service) busyOp(appID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[appID]
}

// record audita no contexto de quem pediu, para a marca de "suporte da plataforma" não se perder no trabalho em segundo plano.
func (s *Service) record(ctx context.Context, orgID, actorID, action, appID string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(context.WithoutCancel(ctx), audit.Entry{OrgID: orgID, ActorID: actorID, Action: action, TargetType: "app", TargetID: appID, Details: details})
	}
}

func (s *Service) alertFailed(ctx context.Context, app *apps.App) {
	if s.Alerts == nil {
		return
	}
	_ = s.Alerts.Create(context.WithoutCancel(ctx), alerts.Alert{
		OrgID: app.OrgID, Kind: alerts.KindBackupFailed, AppID: app.ID, Severity: alerts.SeverityMedium,
		MessageKey: "alert.backup_failed", Params: map[string]any{"app": app.Name},
	})
}

// parse lê o tipo e a data do nome do arquivo; ok = false para qualquer outro nome.
func parse(name string) (kind string, at time.Time, ok bool) {
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	at, err := time.Parse(stampLayout, m[1])
	if err != nil {
		return "", time.Time{}, false
	}
	return m[2], at, true
}

// list devolve os backups do app, do mais novo ao mais velho; sem pasta ainda, a lista é vazia.
func (s *Service) list(ctx context.Context, appID string) ([]Info, error) {
	files, err := s.Runtime.ListBackups(ctx, appID)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Info{}
	for _, f := range files {
		kind, at, ok := parse(f.Name)
		if !ok {
			continue
		}
		out = append(out, Info{Name: f.Name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: f.Size})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// create gera o backup agora; o chamador já garantiu a exclusividade (begin).
func (s *Service) create(ctx context.Context, appID, kind string) (*Info, error) {
	name := s.now().UTC().Format(stampLayout) + "-" + kind + ".tar.gz"
	if err := s.Runtime.BackupDataDir(ctx, appID, name); err != nil {
		return nil, err
	}
	fi, err := s.Runtime.StatBackup(ctx, appID, name)
	if err != nil {
		return nil, err
	}
	_, at, _ := parse(name)
	return &Info{Name: name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: fi.Size}, nil
}

// prune apaga os backups com mais de days dias (e temporários esquecidos), mas nunca o mais recente: se os backups
// novos estiverem falhando, o último bom não some.
func (s *Service) prune(ctx context.Context, appID string, days int, now time.Time) error {
	if files, err := s.Runtime.ListBackups(ctx, appID); err == nil {
		for _, f := range files {
			if strings.HasSuffix(f.Name, ".tmp") && now.Sub(f.ModTime) > staleTmp {
				_ = s.Runtime.RemoveBackup(ctx, appID, f.Name)
			}
		}
	}
	list, err := s.list(ctx, appID)
	if err != nil {
		return err
	}
	cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
	for i, b := range list {
		if i == 0 {
			continue
		}
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if err != nil || !at.Before(cutoff) {
			continue
		}
		if err := s.Runtime.RemoveBackup(ctx, appID, b.Name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// List devolve os backups do app e a operação em andamento.
func (s *Service) List(ctx context.Context, orgID, appID string) (*Listing, error) {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	list, err := s.list(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	return &Listing{AppName: app.Name, Backups: list, Busy: s.busyOp(app.ID)}, nil
}

// run executa fn em segundo plano com o app marcado como ocupado; falha vira log e alerta.
func (s *Service) run(req context.Context, app *apps.App, op string, fn func(ctx context.Context) error) {
	bg := s.baseCtx(app.OrgID)
	if email, ok := audit.SupportFrom(req); ok {
		bg = audit.WithSupport(bg, email)
	}
	go func() {
		defer s.end(app.ID)
		if err := fn(bg); err != nil && bg.Err() == nil {
			s.log().Error("backup falhou", "app", app.Name, "op", op, "err", err)
			s.alertFailed(bg, app)
		}
	}()
}

// StartBackup começa um backup manual e volta na hora; o andamento aparece em List (Busy).
func (s *Service) StartBackup(ctx context.Context, orgID, actorID, appID string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if !s.begin(app.ID, OpBackup) {
		return ErrBusy
	}
	s.run(ctx, app, OpBackup, func(ctx context.Context) error {
		b, err := s.create(ctx, app.ID, KindManual)
		if err != nil {
			return err
		}
		s.record(ctx, orgID, actorID, "backup.create", app.ID, map[string]any{"name": b.Name, "sizeBytes": b.SizeBytes})
		return nil
	})
	return nil
}

// StartRestore começa a restauração do backup e volta na hora. O ambiente é desligado, o estado atual é guardado
// como backup "pre-restore" e só então a pasta de dados é trocada.
func (s *Service) StartRestore(ctx context.Context, orgID, actorID, appID, name string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if _, _, ok := parse(name); !ok {
		return ErrNotFound
	}
	if _, err := s.Runtime.StatBackup(ctx, app.ID, name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	if !s.begin(app.ID, OpRestore) {
		return ErrBusy
	}
	s.run(ctx, app, OpRestore, func(ctx context.Context) error {
		err := s.Stopper.WithStopped(ctx, orgID, actorID, app.ID, "backup_restore", func(ctx context.Context) error {
			if _, err := s.create(ctx, app.ID, KindPreRestore); err != nil {
				return fmt.Errorf("backup de segurança antes de restaurar: %w", err)
			}
			return s.Runtime.RestoreDataDir(ctx, app.ID, name)
		})
		if err != nil {
			return err
		}
		s.record(ctx, orgID, actorID, "backup.restore", app.ID, map[string]any{"name": name})
		return nil
	})
	return nil
}

// Delete apaga um backup.
func (s *Service) Delete(ctx context.Context, orgID, actorID, appID, name string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if _, _, ok := parse(name); !ok {
		return ErrNotFound
	}
	if !s.begin(app.ID, OpBackup) {
		return ErrBusy
	}
	defer s.end(app.ID)
	if err := s.Runtime.RemoveBackup(ctx, app.ID, name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	s.record(ctx, orgID, actorID, "backup.delete", app.ID, map[string]any{"name": name})
	return nil
}

// RemoveAll apaga todos os backups do app (usado quando o app é excluído).
func (s *Service) RemoveAll(ctx context.Context, appID string) error {
	return s.Runtime.RemoveAllBackups(ctx, appID)
}

// RunDaily é a tarefa do agendador (a cada hora): a partir da hora configurada, faz o backup automático dos apps que
// ainda não têm um de hoje e apaga os que passaram do prazo. Se o servidor estava desligado na madrugada, o backup
// sai assim que ele volta.
func (s *Service) RunDaily(ctx context.Context) error {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
	if err != nil {
		return err
	}
	var orgs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		orgs = append(orgs, id)
	}
	rows.Close()
	var firstErr error
	for _, org := range orgs {
		if err := s.runOrg(ctx, org); err != nil && firstErr == nil {
			firstErr = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return firstErr
}

func (s *Service) runOrg(ctx context.Context, orgID string) error {
	st, err := s.Settings.Get(ctx, orgID)
	if err != nil {
		return err
	}
	if st.BackupRetentionDays <= 0 {
		return nil
	}
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return err
	}
	now := s.now()
	due := now.Hour() >= st.BackupHour
	var firstErr error
	for i := range list {
		app := &list[i]
		ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
		if err != nil || ws.State == apps.StatePreparing {
			continue
		}
		if !s.begin(app.ID, OpBackup) {
			continue
		}
		err = s.dailyApp(ctx, app, st, now, due)
		s.end(app.ID)
		if hostDown(err) { // o host do ambiente não responde: pula este (o alerta é o de host indisponível) e retoma na rodada seguinte
			s.log().Info("backup diário adiado: o host do ambiente não responde", "app", app.Name)
			continue
		}
		if err != nil {
			s.log().Error("backup diário falhou", "app", app.Name, "err", err)
			s.alertFailed(ctx, app)
			if firstErr == nil {
				firstErr = err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return firstErr
}

func (s *Service) dailyApp(ctx context.Context, app *apps.App, st *settings.Settings, now time.Time, due bool) error {
	if due {
		existing, err := s.list(ctx, app.ID)
		if err != nil {
			return err
		}
		if !hasAutoOn(existing, now) {
			if _, err := s.create(ctx, app.ID, KindAuto); err != nil {
				return err
			}
		}
	}
	return s.prune(ctx, app.ID, st.BackupRetentionDays, now)
}

// hasAutoOn diz se já há backup automático no dia de now (no fuso de now).
func hasAutoOn(list []Info, now time.Time) bool {
	y, m, d := now.Date()
	for _, b := range list {
		if b.Kind != KindAuto {
			continue
		}
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if err != nil {
			continue
		}
		by, bm, bd := at.In(now.Location()).Date()
		if by == y && bm == m && bd == d {
			return true
		}
	}
	return false
}

// hostDown diz se o erro é de um host de ambientes fora do ar ou perdido (spec 005).
func hostDown(err error) bool {
	var down interface{ HostDown() bool }
	return errors.As(err, &down) && down.HostDown()
}
