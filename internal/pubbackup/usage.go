package pubbackup

import (
	"context"
	"errors"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
)

// Motivos de "sem monitoramento" (FR-030). Os mesmos textos existem nos catálogos da interface.
const (
	MonitorNotFoundHere = "not_found_here"
	MonitorUnsupported  = "publisher_unsupported"
	MonitorReadFailed   = "read_failed"
)

// StorageRefresh é a idade a partir da qual o coletor volta a medir o armazenamento de um app: a medição é um du nos dados (cara),
// então não roda a cada tick; a hora da última medição aparece sempre ao lado do valor.
const StorageRefresh = time.Hour

// PublishedApps devolve os ids dos apps com publicação gerenciada (os que a Operação monitora).
func (s *Service) PublishedApps(ctx context.Context, orgID string) ([]string, error) {
	list, err := s.Repo.ListManaged(ctx, orgID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	return ids, nil
}

// PublishedUsage lê o consumo atual do app (todos os contêineres somados) e grava no estado se ele pode ser monitorado e por quê não.
// state é providers.UsageRunning, UsageStopped ou UsageUnknown; quando o consumo não pode ser lido (outro servidor, destino sem suporte,
// falha), o motivo fica gravado e o erro só volta para falhas inesperadas (para o coletor registrar sem parar os demais apps).
func (s *Service) PublishedUsage(ctx context.Context, orgID, appID string) (state string, memBytes, cpuNanos uint64, err error) {
	state, memBytes, cpuNanos, reason, err := s.readUsage(ctx, orgID, appID)
	ok := reason == ""
	if state == "" {
		state = providers.UsageUnknown
	}
	monitoring := "unavailable"
	if ok {
		monitoring = "ok"
	}
	if uerr := s.Repo.UpdateState(ctx, appID, func(st *State) {
		if st.Monitoring == monitoring && st.MonitoringReason == reason && st.AppState == state {
			return
		}
		st.Monitoring, st.MonitoringReason, st.AppState = monitoring, reason, state
	}); uerr != nil && err == nil {
		err = uerr
	}
	return state, memBytes, cpuNanos, err
}

func (s *Service) readUsage(ctx context.Context, orgID, appID string) (state string, mem, cpu uint64, reason string, err error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if errors.Is(err, publications.ErrNoPublication) {
		return providers.UsageUnknown, 0, 0, MonitorUnsupported, nil
	}
	if err != nil {
		return providers.UsageUnknown, 0, 0, MonitorReadFailed, err
	}
	us, ok := t.Publisher.(providers.UsageSource)
	if !ok {
		return providers.UsageUnknown, 0, 0, MonitorUnsupported, nil
	}
	state, mem, cpu, err = us.Usage(ctx, t.Remote)
	switch {
	case errors.Is(err, providers.ErrNotLocal):
		return providers.UsageUnknown, 0, 0, MonitorNotFoundHere, nil
	case err != nil:
		return providers.UsageUnknown, 0, 0, MonitorReadFailed, err
	}
	return state, mem, cpu, "", nil
}

// RefreshStorage mede de novo o armazenamento do app quando a última medição tem mais de StorageRefresh e alerta o administrador quando
// os dados cruzam 100% do limite (FR-031). Devolve se mediu agora; app sem volumes legíveis aqui não é medido e não é erro.
func (s *Service) RefreshStorage(ctx context.Context, orgID, appID string) (measured bool, err error) {
	st, err := s.Repo.State(ctx, appID)
	if err != nil {
		return false, err
	}
	if st.MeasuredAt != "" {
		if at, perr := time.Parse(time.RFC3339Nano, st.MeasuredAt); perr == nil && s.now().Sub(at) < StorageRefresh {
			return false, nil
		}
	}
	used, ok, err := s.Measure(ctx, orgID, appID, true)
	if err != nil || !ok {
		return false, err
	}
	lim, err := s.Limiter.For(ctx, orgID, appID)
	if err != nil {
		return true, err
	}
	if Band(used, lim.Bytes) == 100 {
		if app, aerr := s.Apps.Get(ctx, orgID, appID); aerr == nil {
			s.alert(ctx, orgID, app, alerts.KindPublishedBackupOverLimit, "alert.published_backup_over_limit", map[string]any{"usedBytes": used, "limitBytes": lim.Bytes})
		}
	}
	return true, nil
}

// MonitorRow é a situação de um app publicado na Operação (sem memória e CPU, que vêm do histórico de amostras).
type MonitorRow struct {
	AppID             string
	AppName           string
	AreaID            string
	State             string
	Monitoring        string
	MonitoringReason  string
	StorageBytes      *int64
	StorageMeasuredAt string
	LimitBytes        int64
	Band              int
}

// MonitorRows lista os apps publicados da organização com estado, motivo de "sem monitoramento", armazenamento e faixa do limite.
func (s *Service) MonitorRows(ctx context.Context, orgID string) ([]MonitorRow, error) {
	list, err := s.Repo.ListManaged(ctx, orgID)
	if err != nil {
		return nil, err
	}
	states, err := s.Repo.States(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MonitorRow, 0, len(list))
	for _, a := range list {
		st, ok := states[a.ID]
		if !ok {
			st = defaultState(a.ID)
		}
		lim, err := s.Limiter.For(ctx, orgID, a.ID)
		if err != nil {
			return nil, err
		}
		row := MonitorRow{
			AppID: a.ID, AppName: a.Name, AreaID: a.AreaID, State: st.AppState, Monitoring: st.Monitoring, MonitoringReason: st.MonitoringReason,
			StorageBytes: st.VolumesBytes, StorageMeasuredAt: st.MeasuredAt, LimitBytes: lim.Bytes,
		}
		if st.VolumesBytes != nil {
			row.Band = Band(*st.VolumesBytes, lim.Bytes)
		}
		out = append(out, row)
	}
	return out, nil
}
