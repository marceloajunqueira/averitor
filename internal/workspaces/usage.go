package workspaces

import (
	"context"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/users"
)

// Usage é o consumo do ambiente de um app na barra do editor: memória só com o ambiente ligado; o disco fica depois de desligar.
type Usage struct {
	State          string `json:"state"`
	MemBytes       int64  `json:"memBytes"`
	MemLimitBytes  int64  `json:"memLimitBytes"`
	DiskBytes      int64  `json:"diskBytes"`
	DiskLimitBytes int64  `json:"diskLimitBytes"`
	DiskMeasuredAt string `json:"diskMeasuredAt,omitempty"`
}

// Usage devolve a última leitura de memória e de disco do ambiente e os limites da Receita; exige acesso ao app.
func (s *Service) Usage(ctx context.Context, u *users.User, appID string) (*Usage, error) {
	app, err := s.Apps.Get(ctx, u.OrgID, appID)
	if err != nil {
		return nil, err
	}
	ok, err := s.CanAccess(ctx, u, app)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoAccess
	}
	ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	out := &Usage{State: ws.State}
	mem, _, disk, diskAt, err := metrics.Latest(ctx, s.DB, "workspace", ws.ID)
	if err != nil {
		return nil, err
	}
	out.DiskBytes, out.DiskMeasuredAt = disk, diskAt
	if ws.State == apps.StateRunning {
		out.MemBytes = mem
	}
	if ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID); err == nil {
		if st, err := s.Settings.Get(ctx, u.OrgID); err == nil {
			if res, err := recipes.ParseResourcesWith(ver.Resources, recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB}); err == nil {
				res = res.WithOverride(app.MemoryMB, app.DiskMB)
				out.MemLimitBytes = int64(res.MemoryMB) << 20
				out.DiskLimitBytes = int64(res.DiskMB) << 20
			}
		}
	}
	return out, nil
}
