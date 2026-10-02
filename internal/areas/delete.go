package areas

import (
	"context"
	"strings"

	"github.com/craftero/craftero/internal/api/apierr"
)

// HasAppsError impede excluir uma área que ainda tem apps; traz os nomes para o admin ver (area.has_apps).
type HasAppsError struct{ Apps []string }

func (e *HasAppsError) Error() string { return "a área ainda tem apps" }
func (e *HasAppsError) APIError() *apierr.Error {
	return apierr.Conflict(apierr.CodeAreaHasApps, map[string]any{"apps": e.Apps})
}

// AppNames devolve os nomes dos apps da área.
func (r *Repo) AppNames(ctx context.Context, areaID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT name FROM apps WHERE area_id=? ORDER BY name`, areaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Delete apaga a área, exceto se ela tiver apps: nesse caso devolve *HasAppsError com a lista.
func (s *Service) Delete(ctx context.Context, orgID, actor, id string) error {
	a, err := s.Repo.Get(ctx, orgID, id)
	if err != nil {
		return err
	}
	names, err := s.Repo.AppNames(ctx, id)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return &HasAppsError{Apps: names}
	}
	if _, err := s.Repo.db.Write.ExecContext(ctx, `DELETE FROM folders WHERE org_id=? AND area_id=?`, orgID, id); err != nil {
		return err
	}
	if err := s.Repo.Delete(ctx, orgID, id); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "area.delete", id, map[string]any{"name": a.Name})
	return nil
}

// Rename troca o nome exibido da área; o identificador (slug) e o espelho no provedor não mudam.
func (s *Service) Rename(ctx context.Context, orgID, actor, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrInvalidName
	}
	if _, err := s.Repo.Get(ctx, orgID, id); err != nil {
		return err
	}
	if _, err := s.Repo.db.Write.ExecContext(ctx, `UPDATE areas SET name=? WHERE org_id=? AND id=?`, name, orgID, id); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "area.rename", id, map[string]any{"name": name})
	return nil
}
