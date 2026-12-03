// Package backups guarda cópias compactadas (tar.gz) da pasta de dados de cada app, para o admin desfazer estragos.
// O backup automático roda uma vez por dia, de madrugada, e as cópias mais velhas que o prazo configurado são apagadas.
package backups

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	"github.com/averitor/averitor/internal/offsite"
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

// Info descreve um backup guardado; Local e External dizem onde há cópia dele (no servidor, no destino externo ou nos dois).
type Info struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"createdAt"`
	SizeBytes int64  `json:"sizeBytes"`
	Local     bool   `json:"local"`
	External  bool   `json:"external"`
}

// Listing é a resposta da listagem: os backups, do mais novo ao mais velho, e a operação em andamento (se houver).
// ExternalError avisa que o destino externo não respondeu (a lista traz só as cópias do servidor).
type Listing struct {
	AppName       string `json:"appName"`
	Backups       []Info `json:"backups"`
	Busy          string `json:"busy"`
	Storage       string `json:"storage"`
	ExternalName  string `json:"externalName"`
	ExternalError bool   `json:"externalError"`
	LocalBytes    int64  `json:"localBytes"`
	ExternalBytes int64  `json:"externalBytes"`
	// Step, Done e Total mostram o andamento da operação em curso (compactar, enviar, baixar); LastError é o motivo da última falha.
	Step        string `json:"step"`
	Done        int64  `json:"done"`
	Total       int64  `json:"total"`
	LastError   string `json:"lastError"`
	LastErrorAt string `json:"lastErrorAt"`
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
	// OpenBackup e WriteBackup levam o arquivo entre o host e o destino externo.
	OpenBackup(ctx context.Context, appID, name string) (io.ReadCloser, error)
	WriteBackup(ctx context.Context, appID, name string, r io.Reader) error
}

// Stopper desliga o ambiente e roda fn com ele desligado e travado (workspaces.Service).
type Stopper interface {
	WithStopped(ctx context.Context, orgID, actorID, appID, reason string, fn func(ctx context.Context) error) error
}

// Service cria, lista, restaura e apaga os backups.
type Service struct {
	retention sync.Map // organizações com uma retenção manual em andamento
	Runtime   Runtime
	Stopper   Stopper
	Apps      *apps.Repo
	Settings  *settings.Service
	Alerts    *alerts.Service
	Audit     *audit.Recorder
	DB        *db.DB
	Log       *slog.Logger
	// Remotes (opcional) monta o destino externo da conexão escolhida nas configurações; sem ele, tudo fica no servidor.
	Remotes Remotes
	// Default (opcional) é o Averitor Padrão da central; sem ele o Padrão é a pasta de backups do servidor.
	Default DefaultDestination
	// Ctx é o contexto do processo: backup e restauração manuais seguem depois que a requisição termina.
	Ctx context.Context
	Now func() time.Time

	mu    sync.Mutex
	busy  map[string]string  // appID -> operação em andamento
	steps map[string]*step   // appID -> etapa e andamento da operação
	fails map[string]failure // appID -> última falha, até a próxima operação dar certo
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
	delete(s.steps, appID)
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
		out = append(out, Info{Name: f.Name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: f.Size, Local: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// create gera o backup agora; o chamador já garantiu a exclusividade (begin).
func (s *Service) create(ctx context.Context, appID, kind string) (*Info, error) {
	s.setStep(appID, StepCompress, 0)
	name := s.now().UTC().Format(stampLayout) + "-" + kind + ".tar.gz"
	if err := s.Runtime.BackupDataDir(ctx, appID, name); err != nil {
		return nil, err
	}
	fi, err := s.Runtime.StatBackup(ctx, appID, name)
	if err != nil {
		return nil, err
	}
	_, at, _ := parse(name)
	return &Info{Name: name, Kind: kind, CreatedAt: at.Format(time.RFC3339), SizeBytes: fi.Size, Local: true}, nil
}

// prune apaga os backups do servidor com mais de days dias (e temporários esquecidos), mas nunca o mais recente: se os
// backups novos estiverem falhando, o último bom não some.
func (s *Service) prune(ctx context.Context, appID string, days int, now time.Time) error {
	list, err := s.list(ctx, appID)
	if err != nil {
		return err
	}
	keep := ""
	if len(list) > 0 {
		keep = list[0].Name
	}
	return s.pruneKeeping(ctx, appID, days, now, keep)
}

// pruneKeeping é o prune do servidor com o backup que nunca sai (keep) escolhido por quem chama: com destino externo, o mais
// recente de todos pode estar lá e não aqui.
func (s *Service) pruneKeeping(ctx context.Context, appID string, days int, now time.Time, keep string) error {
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
	var errs []error
	for _, b := range list {
		if b.Name == keep {
			continue
		}
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if err != nil || !at.Before(cutoff) {
			continue
		}
		// um arquivo que não sai não pode impedir a remoção dos demais
		if err := s.Runtime.RemoveBackup(ctx, appID, b.Name); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// List devolve os backups do app (os do servidor e os do destino externo) e a operação em andamento.
func (s *Service) List(ctx context.Context, orgID, appID string) (*Listing, error) {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	local, err := s.list(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := &Listing{AppName: app.Name, Busy: s.busyOp(app.ID), Storage: dest.storage}
	out.Step, out.Done, out.Total = s.stepOf(app.ID)
	out.LastError, out.LastErrorAt = s.lastFail(app.ID)
	var objs []offsite.Object
	if dest.external() {
		out.ExternalName = dest.name
		if dest.store == nil {
			out.ExternalError = true
		} else if objs, err = dest.store.List(ctx, app.ID); err != nil {
			s.log().Warn("backup externo não respondeu", "app", app.Name, "err", err)
			out.ExternalError, objs = true, nil
		}
	}
	out.Backups = merge(local, objs)
	out.LocalBytes, out.ExternalBytes = sumBytes(out.Backups)
	return out, nil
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
			s.fail(app.ID, err)
			s.alertFailed(bg, app)
		} else if err == nil {
			s.clearFail(app.ID)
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
		dest, err := s.destination(ctx, orgID)
		if err != nil {
			return err
		}
		b, err := s.createStored(offsite.WithLabel(ctx, app.Name), dest, app.ID, KindManual)
		if b != nil {
			s.record(ctx, orgID, actorID, "backup.create", app.ID, map[string]any{"name": b.Name, "sizeBytes": b.SizeBytes, "storage": dest.storage})
		}
		return err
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
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return err
	}
	local := true
	if _, err := s.Runtime.StatBackup(ctx, app.ID, name); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		local = false
	}
	if !local {
		if dest.store == nil {
			if dest.err != nil {
				return dest.err
			}
			return ErrNotFound
		}
		found, err := hasExternal(ctx, dest.store, app.ID, name)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
	}
	if !s.begin(app.ID, OpRestore) {
		return ErrBusy
	}
	s.run(ctx, app, OpRestore, func(ctx context.Context) error {
		// a cópia que só existe no destino externo desce antes de o ambiente ser desligado: o tempo parado é só o da troca
		if !local {
			if err := s.download(ctx, dest.store, app.ID, name); err != nil {
				return err
			}
			defer func() {
				if !dest.keepsLocal() {
					_ = s.Runtime.RemoveBackup(context.WithoutCancel(ctx), app.ID, name)
				}
			}()
		}
		s.setStep(app.ID, StepRestore, 0)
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

// Delete apaga um backup (no servidor e no destino externo).
func (s *Service) Delete(ctx context.Context, orgID, actorID, appID, name string) error {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return err
	}
	if _, _, ok := parse(name); !ok {
		return ErrNotFound
	}
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return err
	}
	if !s.begin(app.ID, OpBackup) {
		return ErrBusy
	}
	defer s.end(app.ID)
	found := false
	if err := s.Runtime.RemoveBackup(ctx, app.ID, name); err == nil {
		found = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if dest.external() {
		if dest.store == nil {
			return dest.err
		}
		had, err := hasExternal(ctx, dest.store, app.ID, name)
		if err != nil {
			return err
		}
		if had {
			if err := dest.store.Delete(ctx, app.ID, name); err != nil {
				return err
			}
			found = true
		}
	}
	if !found {
		return ErrNotFound
	}
	s.record(ctx, orgID, actorID, "backup.delete", app.ID, map[string]any{"name": name})
	return nil
}

// download traz do destino externo o backup que não está no servidor.
func (s *Service) download(ctx context.Context, store offsite.Store, appID, name string) error {
	rc, err := store.Open(ctx, appID, name)
	if err != nil {
		return err
	}
	defer rc.Close()
	s.setStep(appID, StepDownload, 0)
	return s.transfer(ctx, appID, "o download do destino externo", rc, func(ctx context.Context, r io.Reader) error {
		return s.Runtime.WriteBackup(ctx, appID, name, r)
	})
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
	return s.runOrgMode(ctx, orgID, false)
}

// runOrgMode é o runOrg; com pruneOnly só aplica a retenção (nenhum backup novo é criado).
func (s *Service) runOrgMode(ctx context.Context, orgID string, pruneOnly bool) error {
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
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return err
	}
	// antes do primeiro backup do dia, leva os backups antigos ao layout novo (workspaces/); só destinos ainda em v1 têm trabalho
	if dest.external() && dest.pendingLayout() {
		if _, err := s.MigrateLayout(ctx, orgID); err != nil && !errors.Is(err, ErrBusy) {
			s.log().Warn("migração do layout dos backups falhou", "err", err)
		}
		if dest, err = s.destination(ctx, orgID); err != nil {
			return err
		}
	}
	// uma consulta só traz as cópias externas de todos os apps; sem ela não dá para saber o que já existe e nada é feito
	var ext map[string][]offsite.Object
	var firstErr error
	noCreate := false // sem a lista externa só a retenção do servidor roda: criar agora duplicaria
	if dest.external() {
		var all []offsite.Object
		listErr := dest.err
		if dest.store != nil {
			all, listErr = dest.store.List(ctx, "")
		}
		if listErr != nil {
			noCreate, firstErr = true, listErr
		} else if dest.store == nil {
			noCreate = true
		}
		ext = map[string][]offsite.Object{}
		for _, o := range all {
			ext[o.AppID] = append(ext[o.AppID], o)
		}
	}
	now := s.now()
	due := now.Hour() >= st.BackupHour && !noCreate && !pruneOnly
	for i := range list {
		app := &list[i]
		ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
		if err != nil || ws.State == apps.StatePreparing {
			continue
		}
		if !s.begin(app.ID, OpBackup) {
			continue
		}
		err = s.dailyApp(ctx, app, st, dest, ext[app.ID], now, due)
		s.end(app.ID)
		if hostDown(err) { // o host do ambiente não responde: pula este (o alerta é o de host indisponível) e retoma na rodada seguinte
			s.log().Info("backup diário adiado: o host do ambiente não responde", "app", app.Name)
			continue
		}
		if err != nil {
			s.log().Error("backup diário falhou", "app", app.Name, "err", err)
			s.fail(app.ID, err)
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

func (s *Service) dailyApp(ctx context.Context, app *apps.App, st *settings.Settings, dest *destination, objs []offsite.Object, now time.Time, due bool) error {
	local, err := s.list(ctx, app.ID)
	if err != nil {
		return err
	}
	merged := merge(local, objs)
	var createErr error
	if due && !hasAutoOn(merged, now) {
		b, err := s.createStored(offsite.WithLabel(ctx, app.Name), dest, app.ID, KindAuto)
		if err != nil {
			createErr = err
		}
		// o backup existe mesmo com o envio externo falho: entra na retenção
		if b != nil {
			local, objs = s.afterCreate(local, objs, b)
			merged = merge(local, objs)
		}
	}
	// a retenção roda mesmo quando o backup do dia falhou: senão os antigos nunca saem enquanto houver falha
	keep := ""
	if len(merged) > 0 {
		keep = merged[0].Name
	}
	errs := []error{createErr}
	errs = append(errs, s.pruneKeeping(ctx, app.ID, st.BackupRetentionDays, now, keep))
	if dest.store != nil {
		errs = append(errs, s.pruneExternal(ctx, dest.store, app.ID, objs, st.BackupRetentionDays, now, keep))
	}
	return errors.Join(errs...)
}

// afterCreate acrescenta o backup recém-criado às listas já lidas, para a poda do dia enxergar o mais novo.
func (s *Service) afterCreate(local []Info, objs []offsite.Object, b *Info) ([]Info, []offsite.Object) {
	if b.Local {
		local = append(local, *b)
	}
	if b.External {
		objs = append(objs, offsite.Object{Name: b.Name, Size: b.SizeBytes})
	}
	return local, objs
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
