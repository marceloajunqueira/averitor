package backups

import (
	"context"
	"sync"

	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
)

// LayoutStatus é a situação da migração de pastas de um destino externo (spec 007, FR-027).
type LayoutStatus struct {
	Destination string `json:"destination"`
	Key         string `json:"key"`
	Layout      string `json:"layout"` // v1 (ainda há cópias no layout antigo) ou v2 (migrado)
	Moved       int    `json:"moved"`  // cópias e pastas movidas nesta passada
	Left        int    `json:"left"`   // cópias que ainda estão no layout antigo
	Error       string `json:"error,omitempty"`
}

var layoutRuns sync.Map // orgID -> *sync.Mutex: uma migração por organização por vez

// MigrateLayout leva os backups de ambientes de edição do layout antigo para workspaces/ em cada destino externo da organização que
// ainda está em v1, e marca o destino como v2 quando o layout antigo fica vazio. É idempotente e retomável: pode rodar de novo a qualquer
// momento, e enquanto não termina os backups antigos continuam listados e restauráveis (leitura dos dois layouts).
func (s *Service) MigrateLayout(ctx context.Context, orgID string) ([]LayoutStatus, error) {
	mu, _ := layoutRuns.LoadOrStore(orgID, &sync.Mutex{})
	m := mu.(*sync.Mutex)
	if !m.TryLock() {
		return nil, ErrBusy
	}
	defer m.Unlock()
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return nil, err
	}
	var out []LayoutStatus
	for _, p := range dest.parts {
		st := LayoutStatus{Destination: p.name, Key: p.key, Layout: settings.LayoutV2}
		if p.legacy != nil {
			st.Layout = settings.LayoutV1
			res, err := offsite.MigrateLayout(ctx, p.legacy, p.current)
			st.Moved, st.Left = res.Apps+res.Objects, res.Left
			if err != nil {
				st.Error = err.Error()
				s.log().Warn("migração do layout dos backups", "destino", p.name, "err", err)
			}
			if res.Done {
				if err := s.Settings.SetBackupLayout(ctx, orgID, p.key, settings.LayoutV2); err != nil {
					return out, err
				}
				st.Layout = settings.LayoutV2
			}
		}
		out = append(out, st)
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	return out, nil
}
