package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
)

// ErrDiskLimit é devolvido quando o ambiente está acima do limite de disco da Receita.
var ErrDiskLimit = errors.New("o diretório do ambiente passou do limite de disco da Receita")

// measureTimeout limita a medição de um ambiente (maior que o prazo do du dentro dele).
const measureTimeout = 150 * time.Second

// DiskDeps reúne o que a medição de disco usa.
type DiskDeps struct {
	DB      *db.DB
	Apps    *apps.Repo
	Recipes *recipes.Repo
	Alerts  *alerts.Service
	// Settings (opcional) traz o disco padrão para as Receitas que não definem o limite.
	Settings *settings.Service
	// Measure devolve os bytes usados pelo ambiente (docker.Client.DiskUsage).
	Measure func(ctx context.Context, appID string) (int64, error)
}

func (d *DiskDeps) limitBytes(ctx context.Context, app *apps.App) (int64, error) {
	v, err := d.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return 0, err
	}
	def := recipes.DefaultResources
	if d.Settings != nil {
		st, err := d.Settings.Get(ctx, app.OrgID)
		if err != nil {
			return 0, err
		}
		def = recipes.Resources{MemoryMB: st.DefaultMemoryMB, CPUs: st.DefaultCPUs, DiskMB: st.DefaultDiskMB}
	}
	res, err := recipes.ParseResourcesWith(v.Resources, def)
	if err != nil {
		return 0, err
	}
	return int64(res.WithOverride(app.MemoryMB, app.DiskMB).DiskMB) << 20, nil
}

// MeasureApp mede um ambiente, guarda a amostra e gera o alerta disk_limit se passou do limite.
// É chamada pelo agendador (a cada 5 minutos, com o ambiente ligado) e ao parar o ambiente.
func (d *DiskDeps) MeasureApp(ctx context.Context, app *apps.App, ws *apps.Workspace) error {
	used, err := d.Measure(ctx, app.ID)
	if err != nil {
		return fmt.Errorf("medir disco de %s: %w", app.Name, err)
	}
	if _, err := d.DB.Write.ExecContext(ctx,
		`INSERT INTO metrics_samples (ts, scope, workspace_id, disk_bytes) VALUES (?, 'workspace', ?, ?)`, db.Now(), ws.ID, used); err != nil {
		return err
	}
	limit, err := d.limitBytes(ctx, app)
	if err != nil {
		return err
	}
	if used > limit && d.Alerts != nil {
		return d.Alerts.Create(ctx, alerts.Alert{
			OrgID: app.OrgID, Kind: alerts.KindDiskLimit, AppID: app.ID, Severity: alerts.SeverityMedium,
			MessageKey: "alert.disk_limit",
			Params:     map[string]any{"app": app.Name, "usedMB": used >> 20, "limitMB": limit >> 20},
		})
	}
	return nil
}

// Over diz se a última medição do ambiente passou do limite atual da Receita; usada para recusar novo start.
func (d *DiskDeps) Over(ctx context.Context, app *apps.App, ws *apps.Workspace) error {
	var used int64
	err := d.DB.Read.QueryRowContext(ctx,
		`SELECT disk_bytes FROM metrics_samples WHERE scope='workspace' AND workspace_id=? AND disk_bytes > 0 ORDER BY ts DESC, rowid DESC LIMIT 1`, ws.ID).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	limit, err := d.limitBytes(ctx, app)
	if err != nil {
		return err
	}
	if used > limit {
		return ErrDiskLimit
	}
	return nil
}

// hostDown diz se o erro é de um host de ambientes fora do ar ou perdido (spec 005): quem mede o ignora e segue com os outros.
func hostDown(err error) bool {
	var down interface{ HostDown() bool }
	return errors.As(err, &down) && down.HostDown()
}

// DiskJob devolve a tarefa periódica: mede todos os ambientes ligados de todas as organizações.
func DiskJob(d *DiskDeps) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		rows, err := d.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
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
			wss, err := d.Apps.Workspaces(ctx, org)
			if err != nil {
				return err
			}
			for i := range wss {
				ws := &wss[i]
				if ws.State != apps.StateRunning {
					continue
				}
				app, err := d.Apps.Get(ctx, org, ws.AppID)
				if err != nil {
					continue
				}
				// prazo por ambiente: um contêiner travado não pode impedir a medição dos demais
				mctx, cancel := context.WithTimeout(ctx, measureTimeout)
				err = d.MeasureApp(mctx, app, ws)
				cancel()
				if hostDown(err) { // o host do ambiente não responde: pula este, sem falhar a rodada dos demais
					continue
				}
				if err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
		return firstErr
	}
}
