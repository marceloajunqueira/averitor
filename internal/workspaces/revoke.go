package workspaces

import "context"

// SweepRevoked encerra as janelas de quem deixou de ter acesso ao app (não é admin nem está na área) e libera
// os bloqueios que essas pessoas detinham. Roda a cada tick do agendador, bem dentro dos 5 minutos de FR-018.
func (s *Service) SweepRevoked(ctx context.Context) error {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT DISTINCT s.workspace_id, s.user_id
		FROM window_sessions s
		JOIN workspaces w ON w.id = s.workspace_id
		JOIN apps a ON a.id = w.app_id
		JOIN users u ON u.id = s.user_id
		WHERE s.closed_at IS NULL AND u.role != 'admin'
		  AND NOT EXISTS (SELECT 1 FROM area_members m WHERE m.area_id = a.area_id AND m.user_id = s.user_id)`)
	if err != nil {
		return err
	}
	type pair struct{ ws, user string }
	var list []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.ws, &p.user); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	for _, p := range list {
		if err := s.Windows.CloseAll(ctx, p.ws, p.user, ReasonRevoked); err != nil {
			return err
		}
		if err := s.Lock.ReleaseIfHeldBy(ctx, p.ws, p.user); err != nil {
			return err
		}
	}
	return nil
}

// RevokeUser encerra na hora as janelas da pessoa nos ambientes de uma área (chamado ao removê-la da área).
func (s *Service) RevokeUser(ctx context.Context, orgID, areaID, userID string) error {
	list, err := s.Apps.ListByArea(ctx, orgID, areaID)
	if err != nil {
		return err
	}
	for _, a := range list {
		ws, err := s.Apps.WorkspaceByApp(ctx, a.ID)
		if err != nil {
			continue
		}
		if err := s.Windows.CloseAll(ctx, ws.ID, userID, ReasonRevoked); err != nil {
			return err
		}
		if err := s.Lock.ReleaseIfHeldBy(ctx, ws.ID, userID); err != nil {
			return err
		}
	}
	return nil
}
