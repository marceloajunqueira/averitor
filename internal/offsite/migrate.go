package offsite

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// MigrateResult resume uma passada da migração do layout antigo para o novo (spec 007, FR-027).
type MigrateResult struct {
	Apps    int  // apps cuja pasta inteira foi movida (Drive)
	Objects int  // cópias movidas uma a uma (S3 ou pelo fluxo)
	Left    int  // cópias que ainda estão no layout antigo depois da passada
	Done    bool // o layout antigo ficou vazio e sem erros: o destino pode ser marcado como v2
}

// MigrateLayout leva os backups do layout antigo (uma pasta por app na raiz) para o novo (legacy → current), app por app, de forma
// idempotente e retomável: uma passada interrompida continua de onde parou, uma segunda passada não altera nada e nenhuma cópia fica ausente
// em momento algum (copia, confere o tamanho no destino novo e só então apaga a antiga). Os nomes reservados do layout (apps, workspaces,
// averitor-instance) não são apps e ficam como estão. Falha em um app não impede os demais; o erro junta todas as falhas.
func MigrateLayout(ctx context.Context, legacy, current Store) (MigrateResult, error) {
	var res MigrateResult
	if legacy == nil || current == nil || legacy == current {
		res.Done = true
		return res, nil
	}
	objs, err := legacy.List(ctx, "")
	if err != nil {
		return res, fmt.Errorf("listar o layout antigo: %w", err)
	}
	byApp := map[string][]Object{}
	for _, o := range objs {
		if !ReservedAppID(o.AppID) {
			byApp[o.AppID] = append(byApp[o.AppID], o)
		}
	}
	apps := make([]string, 0, len(byApp))
	for a := range byApp {
		apps = append(apps, a)
	}
	sort.Strings(apps)
	var errs []error
	for _, app := range apps {
		if err := ctx.Err(); err != nil {
			return res, errors.Join(append(errs, err)...)
		}
		if mv, ok := legacy.(FolderMover); ok {
			moved, err := mv.MoveApp(ctx, current, app)
			if err != nil {
				errs = append(errs, fmt.Errorf("mover %s: %w", app, err))
				continue
			}
			if moved {
				res.Apps++
				continue
			}
		}
		for _, o := range byApp[app] {
			if err := moveObject(ctx, legacy, current, o); err != nil {
				errs = append(errs, fmt.Errorf("mover %s/%s: %w", app, o.Name, err))
				continue
			}
			res.Objects++
		}
	}
	left, lerr := legacy.List(ctx, "")
	if lerr != nil {
		errs = append(errs, fmt.Errorf("conferir o layout antigo: %w", lerr))
	}
	for _, o := range left {
		if !ReservedAppID(o.AppID) {
			res.Left++
		}
	}
	res.Done = len(errs) == 0 && res.Left == 0
	return res, errors.Join(errs...)
}

// moveObject passa uma cópia ao layout novo: já existe lá com o mesmo tamanho (passada anterior interrompida), ou copia no servidor, ou pelo
// fluxo; confere o tamanho no destino novo e só então apaga a antiga.
func moveObject(ctx context.Context, legacy, current Store, o Object) error {
	if !hasObject(ctx, current, o) {
		copied := false
		if cp, ok := legacy.(ServerCopier); ok {
			if done, err := cp.CopyTo(ctx, current, o.AppID, o.Name); err == nil && done {
				copied = true
			}
		}
		if !copied {
			rc, err := legacy.Open(ctx, o.AppID, o.Name)
			if err != nil {
				return err
			}
			err = current.Put(ctx, o.AppID, o.Name, o.Size, rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
		}
		if !hasObject(ctx, current, o) {
			return errors.New("a cópia no layout novo não confere com a original; a antiga foi mantida")
		}
	}
	return legacy.Delete(ctx, o.AppID, o.Name)
}

// hasObject diz se o destino tem a cópia com o mesmo nome e tamanho.
func hasObject(ctx context.Context, s Store, o Object) bool {
	list, err := s.List(ctx, o.AppID)
	if err != nil {
		return false
	}
	for _, x := range list {
		if x.Name == o.Name && x.Size == o.Size {
			return true
		}
	}
	return false
}
