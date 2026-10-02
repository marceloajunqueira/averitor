package areas

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/craftero/craftero/internal/users"
)

// Mirror é o espelho de uma área em um provedor (organização e equipe) usado por algum app da área.
type Mirror struct {
	ConnectionID string
	Org          string
	TeamID       string
}

// MirrorSource lista os espelhos de uma área (implementado por apps.Repo, que fica acima de areas).
type MirrorSource interface {
	AreaMirrors(ctx context.Context, orgID, areaID string) ([]Mirror, error)
}

// TeamSyncer alinha uma equipe no provedor com os e-mails dados; provedores que não espelham áreas ignoram
// a chamada (implementado por providers.Registry).
type TeamSyncer interface {
	SyncTeam(ctx context.Context, orgID, connID, remoteOrg, teamID string, emails []string) error
}

// Syncer mantém a equipe de cada área no provedor igual aos membros do Craftero (adiciona e remove).
// Depois de tirar alguém da área o acesso ao repositório cai na hora; o reconciliador periódico (5 min)
// cobre falhas e mudanças feitas por fora (FR-018).
type Syncer struct {
	Areas   *Repo
	Users   *users.Store
	Mirrors MirrorSource
	Repos   TeamSyncer
	Log     *slog.Logger
}

// SyncArea alinha a equipe da área em todos os provedores que a espelham.
func (s *Syncer) SyncArea(ctx context.Context, orgID, areaID string) error {
	mirrors, err := s.Mirrors.AreaMirrors(ctx, orgID, areaID)
	if err != nil || len(mirrors) == 0 {
		return err
	}
	ids, err := s.Areas.Members(ctx, areaID)
	if err != nil {
		return err
	}
	emails := make([]string, 0, len(ids))
	for _, id := range ids {
		u, err := s.Users.GetByID(ctx, orgID, id)
		if err != nil {
			continue
		}
		emails = append(emails, u.Email)
	}
	var firstErr error
	for _, m := range mirrors {
		if err := s.Repos.SyncTeam(ctx, orgID, m.ConnectionID, m.Org, m.TeamID, emails); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("sincronizar área %s: %w", areaID, err)
		}
	}
	return firstErr
}

// SyncAll é a tarefa do agendador: sincroniza todas as áreas de todas as organizações.
func (s *Syncer) SyncAll(ctx context.Context, orgIDs func(context.Context) ([]string, error)) error {
	orgs, err := orgIDs(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, org := range orgs {
		list, err := s.Areas.List(ctx, org)
		if err != nil {
			return err
		}
		for _, a := range list {
			if err := s.SyncArea(ctx, org, a.ID); err != nil {
				if s.Log != nil {
					s.Log.Warn("falha ao sincronizar a área", "area", a.Slug, "err", err)
				}
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	return firstErr
}
