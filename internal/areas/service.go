package areas

import (
	"context"
	"strings"

	"github.com/averitor/averitor/internal/audit"
)

// Service aplica as regras de áreas e registra a auditoria.
type Service struct {
	Repo  *Repo
	Audit *audit.Recorder
	// OnMembersChanged, se definido, roda depois de mudar os membros (sincroniza com o provedor).
	OnMembersChanged func(ctx context.Context, orgID, areaID string)
	// OnMemberRemoved, se definido, roda depois de tirar alguém da área (encerra as janelas da pessoa).
	OnMemberRemoved func(ctx context.Context, orgID, areaID, userID string)
}

func (s *Service) record(ctx context.Context, orgID, actor, action, id string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actor, Action: action, TargetType: "area", TargetID: id, Details: details})
	}
}

// Create cria a área; o slug vem do nome e precisa ser único.
func (s *Service) Create(ctx context.Context, orgID, actor, name string) (*Area, error) {
	name = strings.TrimSpace(name)
	if name == "" || Slugify(name) == "" {
		return nil, ErrInvalidName
	}
	a, err := s.Repo.Create(ctx, orgID, name)
	if err != nil {
		return nil, err
	}
	s.record(ctx, orgID, actor, "area.create", a.ID, map[string]any{"name": a.Name})
	return a, nil
}

// AddMember coloca a pessoa na área.
func (s *Service) AddMember(ctx context.Context, orgID, actor, areaID, userID string) error {
	if _, err := s.Repo.Get(ctx, orgID, areaID); err != nil {
		return err
	}
	if err := s.Repo.AddMember(ctx, areaID, userID); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "area.member_add", areaID, map[string]any{"user": userID})
	if s.OnMembersChanged != nil {
		s.OnMembersChanged(ctx, orgID, areaID)
	}
	return nil
}

// SetMemberAdmin faz de um membro da área admin de área (ou tira o papel).
func (s *Service) SetMemberAdmin(ctx context.Context, orgID, actor, areaID, userID string, admin bool) error {
	if _, err := s.Repo.Get(ctx, orgID, areaID); err != nil {
		return err
	}
	if err := s.Repo.SetMemberAdmin(ctx, areaID, userID, admin); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "area.member_admin", areaID, map[string]any{"user": userID, "admin": admin})
	return nil
}

// RemoveMember tira a pessoa da área.
func (s *Service) RemoveMember(ctx context.Context, orgID, actor, areaID, userID string) error {
	if _, err := s.Repo.Get(ctx, orgID, areaID); err != nil {
		return err
	}
	if err := s.Repo.RemoveMember(ctx, areaID, userID); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "area.member_remove", areaID, map[string]any{"user": userID})
	if s.OnMemberRemoved != nil {
		s.OnMemberRemoved(ctx, orgID, areaID, userID)
	}
	if s.OnMembersChanged != nil {
		s.OnMembersChanged(ctx, orgID, areaID)
	}
	return nil
}
