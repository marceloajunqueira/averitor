package pubbackup

import (
	"context"
	"sort"
	"time"

	"github.com/averitor/averitor/internal/offsite"
)

// CoveragePending é a cobertura mostrada para um app publicado ainda sem backup bom (nenhum ciclo rodou depois da publicação).
const CoveragePending = "pending"

// CoverageStale é o que a tela mostra quando o app tem cobertura mas o último backup bom é velho demais: nenhum app aparece
// protegido sem um backup bom recente (SC-004).
const CoverageStale = "stale"

// MaxBackupAge é a idade máxima do último backup bom para o app aparecer como protegido (uma noite perdida ainda é tolerada).
const MaxBackupAge = 48 * time.Hour

// DisplayCoverage é a cobertura mostrada: a gravada (full ou only_env) só vale com um backup bom recente; sem nenhum ainda o app está
// "pending" e, com o último velho demais, "stale". Sem cobertura (none) e publicado por fora (unmanaged) seguem como estão.
func (s *Service) DisplayCoverage(coverage, reason, lastOKAt string) (string, string) {
	if coverage != CoverageFull && coverage != CoverageOnlyEnv {
		return coverage, reason
	}
	if lastOKAt == "" {
		return CoveragePending, ""
	}
	if at, err := time.Parse(time.RFC3339Nano, lastOKAt); err == nil && s.now().Sub(at) > MaxBackupAge {
		return CoverageStale, ""
	}
	return coverage, reason
}

// OverviewApp é uma linha da tela Governança → Backups → apps publicados.
type OverviewApp struct {
	AppID          string      `json:"appId"`
	AppName        string      `json:"appName"`
	AreaID         string      `json:"-"`
	Enabled        bool        `json:"enabled"`
	Coverage       string      `json:"coverage"`
	CoverageReason string      `json:"coverageReason"`
	LastOKAt       string      `json:"lastOkAt"`
	LastError      string      `json:"lastError"`
	LastErrorAt    string      `json:"lastErrorAt"`
	VolumesBytes   *int64      `json:"volumesBytes"`
	MeasuredAt     string      `json:"measuredAt"`
	LimitBytes     int64       `json:"limitBytes"`
	LimitSource    string      `json:"limitSource"`
	OverLimit      bool        `json:"overLimit"`
	Band           int         `json:"band"`
	Busy           string      `json:"busy"`
	Step           string      `json:"step"`
	Done           int64       `json:"done"`
	Total          int64       `json:"total"`
	Backups        []Info      `json:"backups"`
	Raw            AppSettings `json:"-"`
}

// Overview é a situação de todos os apps publicados do tenant.
type Overview struct {
	Storage     string        `json:"storage"`
	Destination string        `json:"destination"`
	Contact     string        `json:"contact"`
	Apps        []OverviewApp `json:"apps"`
}

// Overview junta, sem chamar o Docker nem o destino de publicação (usa a situação gravada a cada ciclo), todos os apps com publicação
// gerenciada pelo Averitor e os que não têm (sem cobertura). As cópias externas vêm de uma consulta só ao destino.
func (s *Service) Overview(ctx context.Context, orgID string) (*Overview, error) {
	managed, err := s.Repo.ListManaged(ctx, orgID)
	if err != nil {
		return nil, err
	}
	unpublished, err := s.Repo.ListUnpublished(ctx, orgID)
	if err != nil {
		return nil, err
	}
	states, err := s.Repo.States(ctx)
	if err != nil {
		return nil, err
	}
	sets, err := s.Repo.AllSettings(ctx)
	if err != nil {
		return nil, err
	}
	dest, err := s.Dest.Destination(ctx, orgID, offsite.SectionApps)
	if err != nil {
		return nil, err
	}
	out := &Overview{Storage: dest.Storage(), Destination: dest.Name(), Apps: []OverviewApp{}}
	var ext map[string][]offsite.Object
	if dest.External() && dest.Store() != nil {
		if all, err := dest.Store().List(ctx, ""); err != nil {
			s.log().Warn("não foi possível listar o backup externo dos apps publicados", "err", err)
		} else {
			ext = map[string][]offsite.Object{}
			for _, o := range all {
				ext[o.AppID] = append(ext[o.AppID], o)
			}
		}
	}
	for _, m := range managed {
		row := OverviewApp{AppID: m.ID, AppName: m.Name, AreaID: m.AreaID, Enabled: true, Coverage: CoveragePending}
		if set, ok := sets[m.ID]; ok {
			row.Enabled, row.Raw = set.Enabled, set
		}
		if st, ok := states[m.ID]; ok {
			row.Coverage, row.CoverageReason = st.Coverage, st.CoverageReason
			row.LastOKAt, row.LastError, row.LastErrorAt = st.LastOKAt, st.LastError, st.LastErrorAt
			row.VolumesBytes, row.MeasuredAt = st.VolumesBytes, st.MeasuredAt
		}
		if !row.Enabled {
			row.Coverage, row.CoverageReason = CoverageNone, ReasonDisabled
		}
		row.Coverage, row.CoverageReason = s.DisplayCoverage(row.Coverage, row.CoverageReason, row.LastOKAt)
		if s.Limiter != nil {
			lim, err := s.Limiter.For(ctx, orgID, m.ID)
			if err != nil {
				return nil, err
			}
			row.LimitBytes, row.LimitSource = lim.Bytes, lim.Source
			out.Contact = lim.Contact
			if row.VolumesBytes != nil {
				row.OverLimit = *row.VolumesBytes > lim.Bytes
				row.Band = Band(*row.VolumesBytes, lim.Bytes)
			}
		}
		row.Busy = s.BusyOp(m.ID)
		row.Step, row.Done, row.Total = s.Step(m.ID)
		local, _ := s.listLocal(m.ID)
		row.Backups = mergeInfos(local, ext[m.ID])
		out.Apps = append(out.Apps, row)
	}
	for _, m := range unpublished {
		out.Apps = append(out.Apps, OverviewApp{AppID: m.ID, AppName: m.Name, AreaID: m.AreaID, Coverage: CoverageUnmanaged, Backups: []Info{}})
	}
	sort.SliceStable(out.Apps, func(i, j int) bool { return out.Apps[i].AppName < out.Apps[j].AppName })
	return out, nil
}

// RefreshCoverage reavalia a cobertura do app agora (depois de ligar ou desligar o backup) e a grava.
func (s *Service) RefreshCoverage(ctx context.Context, orgID, appID string) error {
	in, err := s.inspect(ctx, orgID, appID)
	if err != nil {
		return err
	}
	return s.saveCoverage(ctx, in)
}
