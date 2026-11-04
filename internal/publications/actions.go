package publications

import (
	"context"

	"github.com/averitor/averitor/internal/providers"
)

// Deploy publica de novo o último código do ramo publicado. Recusa se há publicação em andamento, se há versão fixada
// (use Unpin) ou se faltam variáveis obrigatórias.
func (s *Service) Deploy(ctx context.Context, orgID, actorID, appID string) (*Publication, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if t.App.PinnedCommit != "" {
		return nil, ErrPinned
	}
	if err := s.gate(ctx, appID); err != nil {
		return nil, err
	}
	if err := s.preflight(ctx, appID); err != nil {
		return nil, err
	}
	pub, err := s.Begin(ctx, Publication{OrgID: orgID, AppID: appID, Source: SourceManual, CreatedBy: actorID}, false)
	if err != nil {
		return nil, err
	}
	if err := t.Publisher.Deploy(ctx, t.Remote); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível iniciar a publicação: "+providers.Redact(err.Error()))
		return nil, err
	}
	s.Start(t, pub, false)
	return pub, nil
}

// Restart reinicia o app, sem refazer a imagem.
func (s *Service) Restart(ctx context.Context, orgID, actorID, appID string) (*Publication, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if !t.Publisher.Capabilities().Restart {
		return nil, ErrCapability
	}
	if err := s.gate(ctx, appID); err != nil {
		return nil, err
	}
	pub, err := s.Begin(ctx, Publication{OrgID: orgID, AppID: appID, Source: SourceRestart, CreatedBy: actorID}, false)
	if err != nil {
		return nil, err
	}
	if err := t.Publisher.Restart(ctx, t.Remote); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível reiniciar o app: "+providers.Redact(err.Error()))
		return nil, err
	}
	s.Start(t, pub, true)
	return pub, nil
}

// Rollback fixa o commit de uma publicação que deu certo e publica essa versão. Novos pushes deixam de publicar até Unpin.
func (s *Service) Rollback(ctx context.Context, orgID, actorID, appID, publicationID string) (*Publication, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if !t.Publisher.Capabilities().PinnedCommit {
		return nil, ErrCapability
	}
	target, err := s.Repo.Get(ctx, appID, publicationID)
	if err != nil {
		return nil, err
	}
	if target.State != StateSuccess || target.CommitSHA == "" {
		return nil, ErrNotRollbackable
	}
	if err := s.gate(ctx, appID); err != nil {
		return nil, err
	}
	if err := s.preflight(ctx, appID); err != nil {
		return nil, err
	}
	pub, err := s.Begin(ctx, Publication{OrgID: orgID, AppID: appID, Source: SourceRollback, CommitSHA: target.CommitSHA,
		CommitMessage: target.CommitMessage, CreatedBy: actorID}, false)
	if err != nil {
		return nil, err
	}
	if err := t.Publisher.PinCommit(ctx, t.Remote, target.CommitSHA); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível fixar a versão: "+providers.Redact(err.Error()))
		return nil, err
	}
	if err := s.Apps.SetPinnedCommit(ctx, appID, target.CommitSHA); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível registrar a versão fixada.")
		return nil, err
	}
	if err := t.Publisher.Deploy(ctx, t.Remote); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "A versão foi fixada, mas a publicação não iniciou: "+providers.Redact(err.Error()))
		return nil, err
	}
	s.Start(t, pub, false)
	return pub, nil
}

// Unpin volta a seguir o ramo publicado e publica o código mais recente.
func (s *Service) Unpin(ctx context.Context, orgID, actorID, appID string) (*Publication, error) {
	t, err := s.Targets.Resolve(ctx, orgID, appID)
	if err != nil {
		return nil, err
	}
	if !t.Publisher.Capabilities().PinnedCommit {
		return nil, ErrCapability
	}
	if err := s.gate(ctx, appID); err != nil {
		return nil, err
	}
	if err := s.preflight(ctx, appID); err != nil {
		return nil, err
	}
	pub, err := s.Begin(ctx, Publication{OrgID: orgID, AppID: appID, Source: SourceUnpin, CreatedBy: actorID}, false)
	if err != nil {
		return nil, err
	}
	if err := t.Publisher.PinCommit(ctx, t.Remote, ""); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível voltar a seguir o código mais recente: "+providers.Redact(err.Error()))
		return nil, err
	}
	if err := s.Apps.SetPinnedCommit(ctx, appID, ""); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "Não foi possível registrar o fim da versão fixada.")
		return nil, err
	}
	if err := t.Publisher.Deploy(ctx, t.Remote); err != nil {
		s.Fail(ctx, pub, providers.StageStarting, "A publicação não iniciou: "+providers.Redact(err.Error()))
		return nil, err
	}
	s.Start(t, pub, false)
	return pub, nil
}

func (s *Service) preflight(ctx context.Context, appID string) error {
	if s.Preflight == nil {
		return nil
	}
	return s.Preflight(ctx, appID)
}
