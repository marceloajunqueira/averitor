package pubbackup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/providers"
)

// ErrCannotStop recusa restaurar quando o destino de publicação não consegue parar o app: trocar os dados de um app rodando os corromperia.
var ErrCannotStop = &codedError{http.StatusUnprocessableEntity, "restore.cannot_stop", "o destino de publicação não permite parar o app, e os dados só podem ser trocados com ele parado"}

// MountsMissingError lista as pastas de dados do backup que o app não tem hoje (por caminho no contêiner); vira 422 com a lista.
type MountsMissingError struct{ Mounts []string }

func (e *MountsMissingError) Error() string   { return ErrMountsMiss.msg }
func (e *MountsMissingError) Is(t error) bool { return t == ErrMountsMiss }

// APIError implementa apierr.Coded.
func (e *MountsMissingError) APIError() *apierr.Error {
	return apierr.New(http.StatusUnprocessableEntity, ErrMountsMiss.code, map[string]any{"mounts": e.Mounts})
}

// PlanMount é uma pasta de dados do backup e se o app a tem hoje.
type PlanMount struct {
	Mount string `json:"mount"`
	Bytes int64  `json:"bytes"`
	Match string `json:"match"` // ok ou missing
}

// RestorePlan é o que a restauração faria, sem alterar nada: só nomes de variáveis, nunca valores (FR-006).
type RestorePlan struct {
	Backup    Info        `json:"backup"`
	Mounts    []PlanMount `json:"mounts"`
	EnvAdd    []string    `json:"envAdd"`
	EnvChange []string    `json:"envChange"`
	EnvRemove []string    `json:"envRemove"`
	OverLimit bool        `json:"overLimit"`
	// CanStop diz se o destino de publicação consegue parar o app (a restauração exige).
	CanStop bool `json:"canStop"`
}

// stagedArchive é o arquivo do backup já ao alcance para leitura (do servidor ou baixado do destino externo).
type stagedArchive struct {
	path    string
	cleanup func()
	info    Info
}

// fetch devolve o arquivo do backup: o do servidor, ou baixado para uma cópia temporária quando só existe no destino externo.
func (s *Service) fetch(ctx context.Context, orgID, appID, name string) (*stagedArchive, error) {
	if _, _, ok := parse(name); !ok {
		return nil, ErrNotFound
	}
	infos, dest, err := s.list(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	var info *Info
	for i := range infos {
		if infos[i].Name == name {
			info = &infos[i]
			break
		}
	}
	if info == nil {
		return nil, ErrNotFound
	}
	dir := s.Docker.LocalPublishedBackupDir(appID)
	if info.Local {
		return &stagedArchive{path: filepath.Join(dir, name), cleanup: func() {}, info: *info}, nil
	}
	if dest.Store() == nil {
		if err := dest.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tmp := filepath.Join(dir, ".restore-"+name+".tmp")
	rc, err := dest.Store().Open(ctx, appID, name)
	if err != nil {
		if errors.Is(err, offsite.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer rc.Close()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(f, rc); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return &stagedArchive{path: tmp, cleanup: func() { _ = os.Remove(tmp) }, info: *info}, nil
}

func (s *Service) openStaged(a *stagedArchive, orgID string) (*Reader, *os.File, error) {
	f, err := os.Open(a.path)
	if err != nil {
		return nil, nil, err
	}
	r, err := OpenArchive(f, s.Key(orgID))
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return r, f, nil
}

// planFor compara o backup com o estado atual do app: pastas de dados (por caminho de montagem), variáveis e limite.
func (s *Service) planFor(ctx context.Context, orgID string, in *inspection, r *Reader, info Info) (*RestorePlan, error) {
	plan := &RestorePlan{Backup: info, Mounts: []PlanMount{}, EnvAdd: []string{}, EnvChange: []string{}, EnvRemove: []string{}}
	plan.CanStop = in.target.Publisher.Capabilities().Stop
	have := map[string]bool{}
	for _, m := range in.mounts {
		have[m.Destination] = true
	}
	var total int64
	for _, v := range r.Manifest.Volumes {
		match := "missing"
		if have[v.Mount] {
			match = "ok"
		}
		plan.Mounts = append(plan.Mounts, PlanMount{Mount: v.Mount, Bytes: v.Bytes, Match: match})
		total += v.Bytes
	}
	if lim, err := s.Limiter.For(ctx, orgID, in.app.ID); err != nil {
		return nil, err
	} else if total > lim.Bytes {
		plan.OverLimit = true
	}
	cur, err := in.target.Publisher.ListEnv(ctx, in.target.Remote)
	if err != nil {
		return nil, fmt.Errorf("ler as variáveis do destino de publicação: %w", err)
	}
	curBy := map[string]providers.EnvVar{}
	for _, e := range cur {
		curBy[e.Name] = e
	}
	inBackup := map[string]bool{}
	for _, e := range r.Env {
		inBackup[e.Name] = true
		c, ok := curBy[e.Name]
		switch {
		case !ok:
			plan.EnvAdd = append(plan.EnvAdd, e.Name)
		case c.Value != e.Value || c.IsSecret != e.IsSecret:
			plan.EnvChange = append(plan.EnvChange, e.Name)
		}
	}
	for n := range curBy {
		if !inBackup[n] {
			plan.EnvRemove = append(plan.EnvRemove, n)
		}
	}
	sort.Strings(plan.EnvAdd)
	sort.Strings(plan.EnvChange)
	sort.Strings(plan.EnvRemove)
	return plan, nil
}

// restoreChecks valida o que impede a restauração antes de tocar em qualquer coisa: dados que o app não tem mais, limite e capacidade de parar.
func restoreChecks(plan *RestorePlan) error {
	var missing []string
	for _, m := range plan.Mounts {
		if m.Match == "missing" {
			missing = append(missing, m.Mount)
		}
	}
	switch {
	case len(missing) > 0:
		return &MountsMissingError{Mounts: missing}
	case plan.OverLimit:
		return ErrRestoreOver
	case !plan.CanStop:
		return ErrCannotStop
	}
	return nil
}

// Plan mostra o que restaurar o backup faria, sem alterar nada (dry run): pastas de dados, variáveis que entram, mudam e saem (só nomes) e o
// limite. A tela de confirmação usa isto.
func (s *Service) Plan(ctx context.Context, orgID, appID, name string) (*RestorePlan, error) {
	in, err := s.inspectWith(ctx, orgID, appID, true)
	if err != nil {
		return nil, err
	}
	if in.target == nil {
		return nil, ErrUnmanaged
	}
	st, err := s.fetch(ctx, orgID, appID, name)
	if err != nil {
		return nil, err
	}
	defer st.cleanup()
	r, f, err := s.openStaged(st, orgID)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return s.planFor(ctx, orgID, in, r, st.info)
}

// StartRestore valida a restauração e a começa em segundo plano (o contexto do processo), voltando na hora. confirm precisa ser true.
func (s *Service) StartRestore(ctx context.Context, orgID, actorID, appID, name string, confirm bool) error {
	if !confirm {
		return ErrConfirm
	}
	in, err := s.inspectWith(ctx, orgID, appID, true)
	if err != nil {
		return err
	}
	if in.target == nil {
		return ErrUnmanaged
	}
	st, err := s.fetch(ctx, orgID, appID, name)
	if err != nil {
		return err
	}
	st.cleanup()
	if !s.begin(appID, OpRestore) {
		return ErrBusy
	}
	go func() {
		defer s.end(appID)
		if err := s.restoreLocked(s.baseCtx(orgID), orgID, actorID, appID, name); err != nil {
			s.log().Error("restauração de app publicado falhou", "app", appID, "err", err)
		}
	}()
	return nil
}

// Restore restaura o backup agora (síncrono): ver restoreLocked.
func (s *Service) Restore(ctx context.Context, orgID, actorID, appID, name string, confirm bool) error {
	if !confirm {
		return ErrConfirm
	}
	if !s.begin(appID, OpRestore) {
		return ErrBusy
	}
	defer s.end(appID)
	return s.restoreLocked(ctx, orgID, actorID, appID, name)
}

// restoreLocked devolve os dados e as variáveis do app ao estado do backup. Ordem, pensada para nada ser perdido: confere o arquivo e extrai
// os volumes para uma pasta temporária (um arquivo ruim aborta antes de tocar no app); recusa o que não pode ser restaurado (pastas que o
// app não tem, limite, destino que não para o app); guarda uma cópia de segurança do estado atual (só no servidor); para o app; troca os
// volumes (cada um extrai antes e só então troca o conteúdo); espelha as variáveis (as que não estavam no backup saem); reinicia o app.
func (s *Service) restoreLocked(ctx context.Context, orgID, actorID, appID, name string) (err error) {
	in, err := s.inspectWith(ctx, orgID, appID, true)
	if err != nil {
		return err
	}
	if in.target == nil {
		return ErrUnmanaged
	}
	staged, err := s.fetch(ctx, orgID, appID, name)
	if err != nil {
		return err
	}
	defer staged.cleanup()
	reader, file, err := s.openStaged(staged, orgID)
	if err != nil {
		return err
	}
	defer file.Close()
	plan, err := s.planFor(ctx, orgID, in, reader, staged.info)
	if err != nil {
		return err
	}
	if err := restoreChecks(plan); err != nil {
		return err
	}
	runID, err := s.Repo.StartRun(ctx, appID, KindRestore, name)
	if err != nil {
		return err
	}
	_ = s.Repo.UpdateState(ctx, appID, func(st *State) { st.BusyOp = OpRestore })
	defer func() {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		bg := context.WithoutCancel(ctx)
		_ = s.Repo.FinishRun(bg, runID, 0, msg)
		_ = s.Repo.UpdateState(bg, appID, func(st *State) {
			st.BusyOp = ""
			if err != nil {
				st.LastError, st.LastErrorAt = msg, s.now().UTC().Format(time.RFC3339Nano)
			}
		})
		if err != nil {
			s.alert(ctx, orgID, in.app, alerts.KindPublishedBackupFailed, "alert.published_backup_failed", nil)
		}
		s.record(ctx, orgID, actorID, "published_backup.restore", appID, map[string]any{"name": name, "ok": err == nil})
	}()

	// 1. extrair e conferir os volumes (ainda sem tocar no app)
	tmpRun := newRunID()
	tmpLocal, _, err := s.Docker.PublishedTmp(tmpRun)
	if err != nil {
		return err
	}
	defer func() { _ = s.Docker.RemovePublishedTmp(tmpRun) }()
	var need int64
	for _, v := range reader.Manifest.Volumes {
		need += v.Bytes
	}
	if free, ferr := s.free(tmpLocal); ferr == nil && free < uint64(need)*11/10+(64<<20) {
		return fmt.Errorf("%w: livre %d bytes, preciso de cerca de %d para extrair o backup", ErrNoSpace, free, uint64(need)*11/10)
	}
	s.setStep(appID, "extracting", 0, int64(len(reader.Manifest.Volumes)))
	for i := range reader.Manifest.Volumes {
		out, err := os.OpenFile(filepath.Join(tmpLocal, fmt.Sprintf("%d.tar", i)), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = reader.NextVolume(out)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("conferir o backup: %w", err)
		}
	}
	if _, err := reader.NextVolume(io.Discard); err != io.EOF {
		return fmt.Errorf("conferir o backup: %w", ErrCorrupt)
	}

	// 2. cópia de segurança do estado atual (só no servidor), para desfazer
	s.setStep(appID, "pre-restore", 0, 0)
	if _, err := s.runPreRestore(ctx, orgID, actorID, in); err != nil {
		return fmt.Errorf("guardar o estado atual antes de restaurar: %w", err)
	}

	// 3. parar o app, trocar os dados, espelhar as variáveis e reiniciar
	pub, remote := in.target.Publisher, in.target.Remote
	s.setStep(appID, "stopping", 0, 0)
	if err := pub.Stop(ctx, remote); err != nil {
		return fmt.Errorf("parar o app: %w", err)
	}
	byDest := map[string]providers.Mount{}
	for _, m := range in.mounts {
		byDest[m.Destination] = m
	}
	for i, v := range reader.Manifest.Volumes {
		s.setStep(appID, "restore", int64(i), int64(len(reader.Manifest.Volumes)))
		if err := s.Docker.LoadMount(ctx, tmpRun, i, byDest[v.Mount]); err != nil {
			return fmt.Errorf("restaurar %s: %w", v.Mount, err)
		}
	}
	s.setStep(appID, "env", 0, 0)
	set := make([]providers.EnvVar, len(reader.Env))
	for i, e := range reader.Env {
		set[i] = providers.EnvVar{Name: e.Name, Value: e.Value, IsSecret: e.IsSecret}
	}
	if err := pub.SyncEnv(ctx, remote, set, plan.EnvRemove); err != nil {
		return fmt.Errorf("restaurar as variáveis: %w", err)
	}
	s.setStep(appID, "starting", 0, 0)
	if err := restartOrStart(ctx, pub, remote); err != nil {
		return fmt.Errorf("os dados foram restaurados, mas o app não reiniciou: %w", err)
	}
	return nil
}

// restartOrStart reinicia o app aplicando as variáveis novas (ou apenas o liga, quando o destino não reinicia).
func restartOrStart(ctx context.Context, pub providers.Publisher, app providers.RemoteApp) error {
	if pub.Capabilities().Restart {
		return pub.Restart(ctx, app)
	}
	return pub.Start(ctx, app)
}

// runPreRestore faz a cópia de segurança do estado atual (kind pre-restore, só no servidor) sem pedir de novo a vez do app (a restauração já a tem).
func (s *Service) runPreRestore(ctx context.Context, orgID, actorID string, in *inspection) (*Info, error) {
	info, err := s.backupLocked(ctx, orgID, actorID, in.app.ID, KindPreRestore)
	if err != nil {
		return nil, err
	}
	return info, nil
}

// Open abre o arquivo cifrado do backup que está no servidor (download pela tela); só quem administra o tenant chama.
func (s *Service) Open(ctx context.Context, orgID, appID, name string) (io.ReadCloser, int64, error) {
	if _, err := s.Apps.Get(ctx, orgID, appID); err != nil {
		return nil, 0, ErrNotFound
	}
	if _, _, ok := parse(name); !ok {
		return nil, 0, ErrNotFound
	}
	f, err := os.Open(filepath.Join(s.Docker.LocalPublishedBackupDir(appID), name))
	if err != nil {
		return nil, 0, ErrNotFound
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// Delete apaga o backup do servidor e do destino externo; recusa durante um backup ou restauração do app.
func (s *Service) Delete(ctx context.Context, orgID, actorID, appID, name string) error {
	if _, err := s.Apps.Get(ctx, orgID, appID); err != nil {
		return ErrNotFound
	}
	if _, _, ok := parse(name); !ok {
		return ErrNotFound
	}
	if !s.begin(appID, "delete") {
		return ErrBusy
	}
	defer s.end(appID)
	infos, dest, err := s.list(ctx, orgID, appID)
	if err != nil {
		return err
	}
	var info *Info
	for i := range infos {
		if infos[i].Name == name {
			info = &infos[i]
		}
	}
	if info == nil {
		return ErrNotFound
	}
	if info.Local {
		if err := os.Remove(filepath.Join(s.Docker.LocalPublishedBackupDir(appID), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if info.External {
		if dest.Store() == nil {
			return dest.Err()
		}
		if err := dest.Store().Delete(ctx, appID, name); err != nil {
			return err
		}
	}
	s.record(ctx, orgID, actorID, "published_backup.delete", appID, map[string]any{"name": name})
	return nil
}
