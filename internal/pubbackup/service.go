package pubbackup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/settings"
)

// Docker é a parte do cliente Docker que o serviço usa (docker.Client a implementa): pasta temporária e auxiliares de leitura e escrita dos
// volumes do app publicado.
type Docker interface {
	PublishedTmp(runID string) (local, host string, err error)
	RemovePublishedTmp(runID string) error
	MeasureMount(ctx context.Context, runID string, idx int, m providers.Mount) (int64, error)
	DumpMount(ctx context.Context, runID string, idx int, m providers.Mount) error
	LoadMount(ctx context.Context, runID string, idx int, m providers.Mount) error
	LocalPublishedBackupDir(appID string) string
}

// Targets resolve o destino de publicação e o app remoto (publications.Resolver).
type Targets interface {
	Resolve(ctx context.Context, orgID, appID string) (*publications.Target, error)
}

// Destinations monta o destino de backup da organização numa seção (backups.Service).
type Destinations interface {
	Destination(ctx context.Context, orgID, section string) (backups.Destination, error)
}

// Info descreve um backup guardado; Local e External dizem onde há cópia dele.
type Info struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	At        time.Time `json:"at"`
	SizeBytes int64     `json:"bytes"`
	Local     bool      `json:"local"`
	External  bool      `json:"external"`
}

var nameRe = regexp.MustCompile(`^(\d{8}T\d{6}Z)-(auto|manual|pre-restore)\.avpub$`)

const stampLayout = "20060102T150405Z"

func backupName(at time.Time, kind string) string {
	return at.UTC().Format(stampLayout) + "-" + kind + ".avpub"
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

// Service faz o backup, a restauração, o limite de volumes e o monitoramento dos apps publicados.
type Service struct {
	retention sync.Map // organizações com uma retenção manual em andamento
	Repo      *Repo
	Apps      *apps.Repo
	Targets   Targets
	Docker    Docker
	Dest      Destinations
	Settings  *settings.Service
	Limiter   *Limiter
	Alerts    *alerts.Service
	Audit     *audit.Recorder
	// Key devolve a chave que cifra os backups do tenant (derivada da chave mestra por HKDF, uma por tenant).
	Key func(orgID string) []byte
	Log *slog.Logger
	// Ctx é o contexto do processo: backup e restauração manuais seguem depois que a requisição termina.
	Ctx context.Context
	Now func() time.Time
	// FreeSpace devolve o espaço livre da pasta (bytes); padrão: statfs.
	FreeSpace func(dir string) (uint64, error)
	// Concurrency é quantas execuções (de apps diferentes) rodam ao mesmo tempo; padrão 1.
	Concurrency int

	resetDone sync.Map // tenant -> true: a limpeza das operações interrompidas roda uma vez por processo

	mu    sync.Mutex
	busy  map[string]string
	steps map[string]*step
	sem   chan struct{}
}

type step struct {
	name        string
	done, total int64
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

// baseCtx é o contexto do processo roteado para o banco do tenant (trabalho em segundo plano).
func (s *Service) baseCtx(orgID string) context.Context {
	ctx := s.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return orgctx.With(ctx, orgID)
}

func (s *Service) free(dir string) (uint64, error) {
	if s.FreeSpace != nil {
		return s.FreeSpace(dir)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// begin marca o app como ocupado; false se já há uma operação nele.
func (s *Service) begin(appID, op string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == nil {
		s.busy = map[string]string{}
	}
	if s.busy[appID] != "" {
		return false
	}
	s.busy[appID] = op
	return true
}

func (s *Service) end(appID string) {
	s.mu.Lock()
	delete(s.busy, appID)
	delete(s.steps, appID)
	s.mu.Unlock()
}

// BusyOp devolve a operação em andamento no app ("" se nenhuma).
func (s *Service) BusyOp(appID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[appID]
}

func (s *Service) setStep(appID, name string, done, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steps == nil {
		s.steps = map[string]*step{}
	}
	s.steps[appID] = &step{name: name, done: done, total: total}
}

// Step devolve a etapa e o andamento da operação do app (measuring, volume, env, encrypting, uploading, restore...).
func (s *Service) Step(appID string) (name string, done, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.steps[appID]; st != nil {
		return st.name, st.done, st.total
	}
	return "", 0, 0
}

// acquire limita as execuções simultâneas (PUBLISHED_BACKUP_CONCURRENCY) para não degradar o Averitor nem os apps em produção.
func (s *Service) acquire(ctx context.Context) (release func(), err error) {
	s.mu.Lock()
	if s.sem == nil {
		n := s.Concurrency
		if n < 1 {
			n = 1
		}
		s.sem = make(chan struct{}, n)
	}
	sem := s.sem
	s.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) record(ctx context.Context, orgID, actorID, action, appID string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(context.WithoutCancel(ctx), audit.Entry{OrgID: orgID, ActorID: actorID, Action: action, TargetType: "app", TargetID: appID, Details: details})
	}
}

func (s *Service) alert(ctx context.Context, orgID string, app *apps.App, kind, key string, params map[string]any) {
	if s.Alerts == nil {
		return
	}
	if params == nil {
		params = map[string]any{}
	}
	params["app"] = app.Name
	_ = s.Alerts.Create(context.WithoutCancel(ctx), alerts.Alert{OrgID: orgID, Kind: kind, AppID: app.ID, Severity: alerts.SeverityMedium, MessageKey: key, Params: params})
}

// ---------- cobertura ----------

// inspection é o que o serviço sabe de um app publicado numa passada: alvo, montagens e cobertura.
type inspection struct {
	app      *apps.App
	target   *publications.Target
	settings AppSettings
	mounts   []providers.Mount
	coverage string
	reason   string
}

// inspect resolve o destino do app e as montagens de dados e decide a cobertura. publications.ErrNoPublication (publicado fora do Averitor)
// vira cobertura "unmanaged" sem erro; falha ao falar com o Docker ou com o destino é devolvida.
func (s *Service) inspect(ctx context.Context, orgID, appID string) (*inspection, error) {
	return s.inspectWith(ctx, orgID, appID, false)
}

// inspectWith é o inspect; ignoreDisabled lê as montagens mesmo com o backup do app desligado (a cópia de segurança de uma restauração).
func (s *Service) inspectWith(ctx context.Context, orgID, appID string, ignoreDisabled bool) (*inspection, error) {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, ErrNotFound
	}
	in := &inspection{app: app, coverage: CoverageNone}
	if in.settings, err = s.Repo.Settings(ctx, appID); err != nil {
		return nil, err
	}
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if errors.Is(err, publications.ErrNoPublication) {
		in.coverage = CoverageUnmanaged
		return in, nil
	}
	if err != nil {
		return nil, err
	}
	in.target = t
	envs := t.Publisher.Capabilities().Envs
	switch {
	case !in.settings.Enabled && !ignoreDisabled:
		in.coverage, in.reason = CoverageNone, ReasonDisabled
		return in, nil
	case !envs:
		in.coverage, in.reason = CoverageNone, ReasonPublisherNoSuport
		return in, nil
	}
	vs, ok := t.Publisher.(providers.VolumeSource)
	if !ok {
		in.coverage, in.reason = CoverageOnlyEnv, ReasonPublisherNoSuport
		return in, nil
	}
	mounts, err := vs.Mounts(ctx, t.Remote)
	switch {
	case errors.Is(err, providers.ErrNotLocal):
		in.coverage, in.reason = CoverageOnlyEnv, ReasonNotFoundHere
	case err != nil:
		return nil, err
	default:
		in.mounts, in.coverage = mounts, CoverageFull
	}
	return in, nil
}

// ---------- medição e limite ----------

// measureReuse é por quanto tempo uma medição de volumes vale para ligar, reiniciar e republicar (evita medir a cada clique).
const measureReuse = 60 * time.Second

func newRunID() string { return db.NewID() }

// measureMounts soma o tamanho das montagens; a pasta temporária da medição é removida ao fim.
func (s *Service) measureMounts(ctx context.Context, mounts []providers.Mount) (int64, error) {
	if len(mounts) == 0 {
		return 0, nil
	}
	runID := newRunID()
	defer func() { _ = s.Docker.RemovePublishedTmp(runID) }()
	var total int64
	for i, m := range mounts {
		n, err := s.Docker.MeasureMount(ctx, runID, i, m)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// Measure devolve o tamanho dos volumes do app e grava a medição. measurable é false quando os volumes não podem ser lidos neste servidor
// (destino em outro servidor, sem suporte, backup desligado ou publicado fora do Averitor). Uma medição de menos de um minuto é reaproveitada
// (force = false).
func (s *Service) Measure(ctx context.Context, orgID, appID string, force bool) (bytes int64, measurable bool, err error) {
	if !force {
		if st, err := s.Repo.State(ctx, appID); err == nil && st.VolumesBytes != nil && st.MeasuredAt != "" {
			if at, perr := time.Parse(time.RFC3339Nano, st.MeasuredAt); perr == nil {
				if age := s.now().Sub(at); age >= 0 && age < measureReuse {
					return *st.VolumesBytes, true, nil
				}
			}
		}
	}
	in, err := s.inspectForMeasure(ctx, orgID, appID)
	if err != nil || in == nil {
		return 0, false, err
	}
	total, err := s.measureMounts(ctx, in.mounts)
	if err != nil {
		return 0, false, err
	}
	stamp := s.now().UTC().Format(time.RFC3339Nano)
	if err := s.Repo.UpdateState(ctx, appID, func(st *State) { st.VolumesBytes, st.MeasuredAt = &total, stamp }); err != nil {
		return total, true, err
	}
	return total, true, nil
}

// inspectForMeasure devolve as montagens do app independentemente de o backup estar ligado (o limite vale mesmo com o backup desligado);
// nil quando não há volumes legíveis neste servidor.
func (s *Service) inspectForMeasure(ctx context.Context, orgID, appID string) (*inspection, error) {
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return nil, ErrNotFound
	}
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if errors.Is(err, publications.ErrNoPublication) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	vs, ok := t.Publisher.(providers.VolumeSource)
	if !ok {
		return nil, nil
	}
	mounts, err := vs.Mounts(ctx, t.Remote)
	if errors.Is(err, providers.ErrNotLocal) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &inspection{app: app, target: t, mounts: mounts}, nil
}

// Check implementa Gate: recusa ligar, reiniciar e republicar quando os volumes do app passam do limite. Falha de medição não bloqueia
// ("falha abre"): é registrada e a ação segue. O app em execução nunca é derrubado por aqui.
func (s *Service) Check(ctx context.Context, appID string) error {
	orgID, err := s.Repo.OrgOf(ctx, appID)
	if err != nil {
		return nil
	}
	used, ok, err := s.Measure(ctx, orgID, appID, false)
	if err != nil {
		s.log().Warn("não foi possível medir os volumes do app; a ação segue", "app", appID, "err", err)
		return nil
	}
	if !ok {
		return nil
	}
	lim, err := s.Limiter.For(ctx, orgID, appID)
	if err != nil {
		s.log().Warn("não foi possível ler o limite de volumes; a ação segue", "app", appID, "err", err)
		return nil
	}
	if used > lim.Bytes {
		if app, err := s.Apps.Get(ctx, orgID, appID); err == nil {
			s.alert(ctx, orgID, app, alerts.KindPublishedBackupOverLimit, "alert.published_backup_over_limit", map[string]any{"usedBytes": used, "limitBytes": lim.Bytes})
		}
		return &VolumeLimitError{UsedBytes: used, LimitBytes: lim.Bytes, Contact: lim.Contact}
	}
	return nil
}

var _ Gate = (*Service)(nil)

// ---------- listagem ----------

// Listing é a situação e a lista de backups de um app publicado.
type Listing struct {
	State       State
	Settings    AppSettings
	Backups     []Info
	Runs        []Run
	Storage     string
	Destination string
	Limit       EffectiveLimit
	Busy        string
}

func (s *Service) listLocal(appID string) ([]Info, error) {
	dir := s.Docker.LocalPublishedBackupDir(appID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		kind, at, ok := parse(e.Name())
		if !ok || e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), Kind: kind, At: at, SizeBytes: info.Size(), Local: true})
	}
	return out, nil
}

func mergeInfos(local []Info, ext []offsite.Object) []Info {
	byName := map[string]*Info{}
	out := []Info{} // nunca nulo: a API devolve [] e a tela não precisa tratar null
	for _, l := range local {
		l := l
		out = append(out, l)
		byName[l.Name] = &out[len(out)-1]
	}
	for _, o := range ext {
		kind, at, ok := parse(o.Name)
		if !ok {
			continue
		}
		if i, ok := byName[o.Name]; ok {
			i.External = true
			continue
		}
		out = append(out, Info{Name: o.Name, Kind: kind, At: at, SizeBytes: o.Size, External: true})
		byName[o.Name] = &out[len(out)-1]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// list junta as cópias do servidor e as do destino externo, da mais nova à mais velha; o destino externo indisponível não esconde as locais.
func (s *Service) list(ctx context.Context, orgID, appID string) ([]Info, backups.Destination, error) {
	dest, err := s.Dest.Destination(ctx, orgID, offsite.SectionApps)
	if err != nil {
		return nil, dest, err
	}
	local, err := s.listLocal(appID)
	if err != nil {
		return nil, dest, err
	}
	var ext []offsite.Object
	if dest.External() && dest.Store() != nil {
		if ext, err = dest.Store().List(ctx, appID); err != nil {
			s.log().Warn("não foi possível listar o backup externo dos apps publicados", "app", appID, "err", err)
			ext = nil
		}
	}
	return mergeInfos(local, ext), dest, nil
}

// List devolve a situação, a configuração, o limite, o histórico e os backups do app.
func (s *Service) List(ctx context.Context, orgID, appID string) (*Listing, error) {
	if _, err := s.Apps.Get(ctx, orgID, appID); err != nil {
		return nil, ErrNotFound
	}
	infos, dest, err := s.list(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	out := &Listing{Backups: infos, Busy: s.BusyOp(appID), Storage: dest.Storage(), Destination: dest.Name()}
	if out.State, err = s.Repo.State(ctx, appID); err != nil {
		return nil, err
	}
	if out.Settings, err = s.Repo.Settings(ctx, appID); err != nil {
		return nil, err
	}
	if out.Runs, err = s.Repo.Runs(ctx, appID, 30); err != nil {
		return nil, err
	}
	if s.Limiter != nil {
		if out.Limit, err = s.Limiter.For(ctx, orgID, appID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---------- backup ----------

// Backup faz o backup do app agora (volumes e variáveis, cifrados) e o guarda no servidor e/ou no destino externo configurado. kind é auto,
// manual ou pre-restore (este fica só no servidor). Um backup ou restauração por app por vez.
func (s *Service) Backup(ctx context.Context, orgID, actorID, appID, kind string) (*Info, error) {
	if !s.begin(appID, OpBackup) {
		return nil, ErrBusy
	}
	defer s.end(appID)
	return s.backupLocked(ctx, orgID, actorID, appID, kind)
}

// StartBackup valida e começa um backup manual em segundo plano (o contexto do processo, não o da requisição) e volta na hora.
func (s *Service) StartBackup(ctx context.Context, orgID, actorID, appID string) error {
	in, err := s.inspect(ctx, orgID, appID)
	if err != nil {
		return err
	}
	switch {
	case in.coverage == CoverageUnmanaged:
		return ErrUnmanaged
	case in.reason == ReasonDisabled:
		return ErrDisabled
	}
	if !s.begin(appID, OpBackup) {
		return ErrBusy
	}
	go func() {
		defer s.end(appID)
		bg := s.baseCtx(orgID)
		if _, err := s.backupLocked(bg, orgID, actorID, appID, KindManual); err != nil {
			s.log().Error("backup manual de app publicado falhou", "app", appID, "err", err)
		}
	}()
	return nil
}

// BackupAllResult diz quantos apps entraram na fila do backup de todos e quantos ficaram de fora.
type BackupAllResult struct {
	Started int `json:"started"`
	Skipped int `json:"skipped"`
}

// StartBackupAll começa o backup manual de todos os apps publicados com o backup ligado. Quem está ocupado, desligado ou sem
// cobertura fica de fora (Skipped); a concorrência é a do serviço, então os demais esperam a vez em segundo plano.
func (s *Service) StartBackupAll(ctx context.Context, orgID, actorID string) (BackupAllResult, error) {
	list, err := s.Repo.ListManaged(ctx, orgID)
	if err != nil {
		return BackupAllResult{}, err
	}
	var res BackupAllResult
	for _, m := range list {
		if err := s.StartBackup(ctx, orgID, actorID, m.ID); err != nil {
			res.Skipped++
			continue
		}
		res.Started++
	}
	return res, nil
}

func (s *Service) backupLocked(ctx context.Context, orgID, actorID, appID, kind string) (info *Info, err error) {
	in, err := s.inspectWith(ctx, orgID, appID, kind == KindPreRestore)
	if err != nil {
		return nil, err
	}
	if kind != KindPreRestore {
		if err := s.saveCoverage(ctx, in); err != nil {
			return nil, err
		}
	}
	switch {
	case in.coverage == CoverageUnmanaged:
		return nil, ErrUnmanaged
	case in.reason == ReasonDisabled:
		return nil, ErrDisabled
	case in.coverage == CoverageNone:
		return nil, ErrUnmanaged
	}
	dest, err := s.Dest.Destination(ctx, orgID, offsite.SectionApps)
	if err != nil {
		return nil, err
	}
	destName := "Averitor Padrão"
	if dest.External() && kind != KindPreRestore {
		destName = dest.Name()
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runID, err := s.Repo.StartRun(ctx, appID, kind, destName)
	if err != nil {
		return nil, err
	}
	_ = s.Repo.UpdateState(ctx, appID, func(st *State) { st.BusyOp = OpBackup })
	var written int64
	defer func() {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		_ = s.Repo.FinishRun(context.WithoutCancel(ctx), runID, written, msg)
		_ = s.Repo.UpdateState(context.WithoutCancel(ctx), appID, func(st *State) {
			st.BusyOp = ""
			if err != nil {
				st.LastError, st.LastErrorAt = msg, s.now().UTC().Format(time.RFC3339Nano)
			}
		})
		if err != nil {
			s.alert(ctx, orgID, in.app, alerts.KindPublishedBackupFailed, "alert.published_backup_failed", nil)
			s.record(ctx, orgID, actorID, "published_backup.run", appID, map[string]any{"kind": kind, "ok": false})
		} else {
			s.record(ctx, orgID, actorID, "published_backup.run", appID, map[string]any{"kind": kind, "ok": true, "name": info.Name, "sizeBytes": info.SizeBytes})
		}
	}()
	return s.runBackup(ctx, orgID, in, dest, kind, &written)
}

func (s *Service) saveCoverage(ctx context.Context, in *inspection) error {
	return s.Repo.UpdateState(ctx, in.app.ID, func(st *State) { st.Coverage, st.CoverageReason = in.coverage, in.reason })
}

func (s *Service) runBackup(ctx context.Context, orgID string, in *inspection, dest backups.Destination, kind string, written *int64) (*Info, error) {
	app := in.app
	runID := newRunID()
	tmpLocal, _, err := s.Docker.PublishedTmp(runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.Docker.RemovePublishedTmp(runID) }()

	// 1. medir: acima do limite os volumes são pulados (as variáveis seguem) e a pessoa é avisada
	s.setStep(app.ID, "measuring", 0, int64(len(in.mounts)))
	mounts := in.mounts
	var total int64
	sizes := make([]int64, len(mounts))
	for i, m := range mounts {
		n, err := s.Docker.MeasureMount(ctx, runID, i, m)
		if err != nil {
			return nil, fmt.Errorf("medir %s: %w", m.Destination, err)
		}
		sizes[i], total = n, total+n
	}
	stamp := s.now().UTC().Format(time.RFC3339Nano)
	_ = s.Repo.UpdateState(ctx, app.ID, func(st *State) { st.VolumesBytes, st.MeasuredAt = &total, stamp })
	lim, err := s.Limiter.For(ctx, orgID, app.ID)
	if err != nil {
		return nil, err
	}
	coverage, reason := in.coverage, in.reason
	if total > lim.Bytes {
		mounts, coverage, reason = nil, CoverageOnlyEnv, ReasonOverLimit
		s.alert(ctx, orgID, app, alerts.KindPublishedBackupOverLimit, "alert.published_backup_over_limit", map[string]any{"usedBytes": total, "limitBytes": lim.Bytes})
		total = 0
	}

	// 2. espaço no servidor: o tar de cada volume e o arquivo cifrado ocupam, juntos, cerca de 2× os dados
	dir := s.Docker.LocalPublishedBackupDir(app.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if free, err := s.free(dir); err == nil && free < uint64(total)*22/10+(64<<20) {
		s.alert(ctx, orgID, app, alerts.KindPublishedBackupFailed, "alert.published_backup_no_space", nil)
		return nil, fmt.Errorf("%w: livre %d bytes, preciso de cerca de %d", ErrNoSpace, free, uint64(total)*22/10)
	}

	// 3. copiar os volumes (somente leitura; o app não é parado)
	var vols []VolumeFile
	for i, m := range mounts {
		s.setStep(app.ID, "volume", int64(i), int64(len(mounts)))
		if err := s.Docker.DumpMount(ctx, runID, i, m); err != nil {
			if isNotDirectory(err) {
				continue
			}
			return nil, fmt.Errorf("copiar %s: %w", m.Destination, err)
		}
		vols = append(vols, VolumeFile{Mount: m, Path: filepath.Join(tmpLocal, fmt.Sprintf("%d.tar", i))})
	}

	// 4. variáveis
	s.setStep(app.ID, "env", 0, 0)
	env, err := in.target.Publisher.ListEnv(ctx, in.target.Remote)
	if err != nil {
		return nil, fmt.Errorf("ler as variáveis do destino de publicação: %w", err)
	}

	// 5. cifrar para um arquivo temporário, conferir e guardar
	now := s.now().UTC()
	name := backupName(now, kind)
	staging := filepath.Join(dir, "."+name+".tmp")
	defer func() { _ = os.Remove(staging) }()
	s.setStep(app.ID, "encrypting", 0, 0)
	if err := s.writeStaged(staging, orgID, app.ID, kind, now, env, vols); err != nil {
		return nil, err
	}
	fi, err := os.Stat(staging)
	if err != nil {
		return nil, err
	}
	*written = fi.Size()
	if err := s.verifyStaged(staging, orgID); err != nil {
		return nil, fmt.Errorf("a conferência do backup falhou: %w", err)
	}

	// 6. guardar: o servidor (sempre nos pre-restore) e/ou o destino externo
	info := &Info{Name: name, Kind: kind, At: now, SizeBytes: fi.Size()}
	keepLocal := kind == KindPreRestore || !dest.External() || dest.KeepsLocal()
	var uploadErr error
	if kind != KindPreRestore && dest.External() {
		uploadErr = s.upload(ctx, dest, app, staging, name, fi.Size())
		info.External = uploadErr == nil
	}
	if keepLocal {
		if err := os.Rename(staging, filepath.Join(dir, name)); err != nil {
			return nil, err
		}
		info.Local = true
	}
	st := s.now().UTC().Format(time.RFC3339Nano)
	if saveErr := s.Repo.UpdateState(ctx, app.ID, func(x *State) {
		x.Coverage, x.CoverageReason = coverage, reason
		if uploadErr == nil {
			x.LastOKAt, x.LastError, x.LastErrorAt = st, "", ""
		}
	}); saveErr != nil {
		return info, saveErr
	}
	if uploadErr != nil {
		return info, fmt.Errorf("o backup foi guardado no servidor, mas o envio ao destino externo falhou: %w", uploadErr)
	}
	return info, nil
}

func isNotDirectory(err error) bool { return errors.Is(err, providers.ErrNotDirectory) }

func (s *Service) writeStaged(path, orgID, appID, kind string, at time.Time, env []providers.EnvVar, vols []VolumeFile) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	m := Manifest{AppID: appID, CreatedAt: at.Format(time.RFC3339), Kind: kind, Publisher: "coolify"}
	if err := WriteArchive(f, s.Key(orgID), m, env, vols); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// verifyStaged lê o arquivo gravado de ponta a ponta com a chave do tenant e confere cada volume pelo sha256 do manifesto (FR-018).
func (s *Service) verifyStaged(path, orgID string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	a, err := OpenArchive(f, s.Key(orgID))
	if err != nil {
		return err
	}
	return a.Verify()
}

func (s *Service) upload(ctx context.Context, dest backups.Destination, app *apps.App, path, name string, size int64) error {
	if dest.Store() == nil {
		if err := dest.Err(); err != nil {
			return err
		}
		return errors.New("destino externo indisponível")
	}
	s.setStep(app.ID, "uploading", 0, size)
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return dest.Store().Put(offsite.WithLabel(ctx, app.Name), app.ID, name, size, &progressReader{r: f, on: func(n int64) { s.setStep(app.ID, "uploading", n, size) }})
}

type progressReader struct {
	r  io.Reader
	n  int64
	on func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	p.on(p.n)
	return n, err
}
