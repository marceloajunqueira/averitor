package pubbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
)

// maxPreRestore é quantas cópias de segurança feitas antes de restaurar (só no servidor) ficam por app.
const maxPreRestore = 3

// staleTmp é a idade a partir da qual um temporário de backup esquecido é apagado.
const staleTmp = 24 * time.Hour

// RunDaily é a tarefa do agendador (a cada hora): a partir da hora configurada, faz o backup automático dos apps publicados que ainda não
// têm um de hoje, mantém a cobertura de cada app em dia e aplica a retenção (a mesma dos backups dos ambientes). A falha de um app não
// impede os demais.
func (s *Service) RunDaily(ctx context.Context) error {
	if tenant, _ := orgctx.ID(ctx); true {
		if _, done := s.resetDone.LoadOrStore(tenant, true); !done {
			if n, err := s.Repo.ResetBusy(ctx); err != nil {
				s.log().Warn("não foi possível limpar as operações de backup interrompidas", "err", err)
			} else if n > 0 {
				s.log().Warn("operações de backup de apps publicados interrompidas por uma queda foram marcadas como falha", "apps", n)
			}
		}
	}
	rows, err := s.Repo.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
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
	var first error
	for _, org := range orgs {
		if err := s.runOrg(ctx, org); err != nil && first == nil {
			first = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	_ = s.Repo.PruneRuns(ctx, s.now())
	return first
}

func (s *Service) runOrg(ctx context.Context, orgID string) error {
	return s.runOrgMode(ctx, orgID, false)
}

// runOrgMode é o runOrg; com pruneOnly só aplica a retenção (nenhum backup novo é criado).
func (s *Service) runOrgMode(ctx context.Context, orgID string, pruneOnly bool) error {
	list, err := s.Repo.ListManaged(ctx, orgID)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	st, err := s.Settings.PublishedBackup(ctx, orgID)
	if err != nil {
		return err
	}
	dest, err := s.Dest.Destination(ctx, orgID, offsite.SectionApps)
	if err != nil {
		return err
	}
	// uma consulta só traz as cópias externas de todos os apps; sem ela não dá para saber o que já existe e nada é feito
	var ext map[string][]offsite.Object
	var first error
	noCreate := false // sem a lista externa só a retenção do servidor roda: criar agora duplicaria
	if dest.External() {
		var all []offsite.Object
		listErr := dest.Err()
		if dest.Store() != nil {
			all, listErr = dest.Store().List(ctx, "")
		}
		if listErr != nil {
			noCreate, first = true, listErr
		} else if dest.Store() == nil {
			noCreate = true
		}
		ext = map[string][]offsite.Object{}
		for _, o := range all {
			ext[o.AppID] = append(ext[o.AppID], o)
		}
	}
	now := s.now()
	due := st.RetentionDays > 0 && now.Hour() >= st.Hour && !noCreate && !pruneOnly
	for _, m := range list {
		if err := s.dailyApp(ctx, orgID, m, st.RetentionDays, dest, ext[m.ID], now, due); err != nil {
			s.log().Error("backup diário de app publicado falhou", "app", m.Name, "err", err)
			if first == nil {
				first = err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return first
}

func (s *Service) dailyApp(ctx context.Context, orgID string, m ManagedApp, days int, dest backups.Destination, objs []offsite.Object, now time.Time, due bool) error {
	set, err := s.Repo.Settings(ctx, m.ID)
	if err != nil {
		return err
	}
	if !set.Enabled {
		return s.Repo.UpdateState(ctx, m.ID, func(st *State) { st.Coverage, st.CoverageReason = CoverageNone, ReasonDisabled })
	}
	local, err := s.listLocal(m.ID)
	if err != nil {
		return err
	}
	merged := mergeInfos(local, objs)
	var backupErr error
	if !due || hasAutoOn(merged, now) {
		// sem backup nesta rodada: mantém a cobertura em dia para a tela (um app novo já aparece como protegido ou com o motivo)
		if in, err := s.inspect(ctx, orgID, m.ID); err == nil {
			_ = s.saveCoverage(ctx, in)
		}
	}
	if due && !hasAutoOn(merged, now) {
		if !s.begin(m.ID, OpBackup) {
			return nil // há outra operação no app: tenta na próxima hora
		}
		info, err := s.backupLocked(ctx, orgID, "", m.ID, KindAuto)
		s.end(m.ID)
		switch {
		case err == nil, info != nil: // o backup existe (mesmo com o envio externo falho): entra na retenção
			if info != nil {
				local, objs = appendInfo(local, objs, info)
				merged = mergeInfos(local, objs)
			}
			backupErr = err
		case errors.Is(err, ErrBusy), errors.Is(err, ErrDisabled), errors.Is(err, ErrUnmanaged):
			// nada a fazer: a cobertura já foi registrada
		default:
			backupErr = err
		}
	}
	if days > 0 {
		if err := s.prune(ctx, m.ID, days, now, merged, dest, objs); err != nil && backupErr == nil {
			backupErr = err
		}
	}
	return backupErr
}

func appendInfo(local []Info, objs []offsite.Object, b *Info) ([]Info, []offsite.Object) {
	if b.Local {
		local = append(local, *b)
	}
	if b.External {
		objs = append(objs, offsite.Object{AppID: "", Name: b.Name, Size: b.SizeBytes})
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
		by, bm, bd := b.At.In(now.Location()).Date()
		if by == y && bm == m && bd == d {
			return true
		}
	}
	return false
}

// prune aplica a retenção: apaga as cópias (do servidor e do destino externo) com mais de days dias, mas nunca a mais recente que não é
// cópia de segurança de restauração (se os backups novos estiverem falhando, o último bom não some); as cópias de segurança de restauração,
// que só existem no servidor, ficam limitadas às maxPreRestore mais recentes; temporários esquecidos são apagados.
func (s *Service) prune(ctx context.Context, appID string, days int, now time.Time, merged []Info, dest backups.Destination, _ []offsite.Object) error {
	dir := s.Docker.LocalPublishedBackupDir(appID)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > staleTmp {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
			}
		}
	}
	keep := ""
	for _, b := range merged { // merged vem da mais nova à mais velha
		if b.Kind != KindPreRestore {
			keep = b.Name
			break
		}
	}
	cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
	var errs []error
	pre, dropped := 0, 0
	for _, b := range merged {
		drop := false
		switch {
		case b.Kind == KindPreRestore:
			pre++
			drop = pre > maxPreRestore || b.At.Before(cutoff)
		case b.Name != keep && b.At.Before(cutoff):
			drop = true
		}
		if !drop {
			continue
		}
		dropped++
		if b.Local {
			if err := os.Remove(filepath.Join(dir, b.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if b.External && dest.Store() != nil {
			if err := dest.Store().Delete(ctx, appID, b.Name); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if dropped > 0 {
		s.log().Info("retenção do backup de app publicado", "app", appID, "dias", days, "listados", len(merged), "vencidos", dropped, "falhas", len(errs))
	}
	return errors.Join(errs...)
}

// StartRetention aplica agora a retenção configurada aos backups dos apps publicados da organização, sem criar backups novos.
// Volta logo; a poda corre em segundo plano. ErrBusy se já houver uma em andamento.
func (s *Service) StartRetention(orgID string) error {
	if _, running := s.retention.LoadOrStore(orgID, true); running {
		return ErrBusy
	}
	go func() {
		defer s.retention.Delete(orgID)
		ctx, cancel := context.WithTimeout(s.baseCtx(orgID), 6*time.Hour)
		defer cancel()
		if err := s.runOrgMode(ctx, orgID, true); err != nil {
			s.log().Error("retenção manual dos backups de apps publicados falhou", "err", err)
		}
	}()
	return nil
}
