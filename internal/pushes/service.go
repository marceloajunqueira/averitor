package pushes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/users"
	"github.com/craftero/craftero/internal/workspaces"
)

// holderSlack tolera a demora do aviso de push depois de a pessoa liberar o editor.
const holderSlack = 10 * time.Minute

// Service registra os pushes e a auditoria deles.
type Service struct {
	Repo  *Repo
	Users *users.Store
	Locks *workspaces.Lock
	Apps  *apps.Repo
	Audit *audit.Recorder
	// Bot devolve o login da identidade técnica do Craftero no provedor do repositório (conta que usa a chave de implantação
	// do ambiente de edição); vazio = desconhecido, e todo envio é tratado como externo.
	Bot func(ctx context.Context, orgID string, app *apps.App) string
	Now func() time.Time
}

// Input é um aviso de push validado (a assinatura já foi conferida).
type Input struct {
	OrgID           string
	App             *apps.App
	Provider        string // github ou gitea
	DeliveryID      string
	Body            []byte
	PublishedBranch string
}

// Result é o que o tratamento do push devolve.
type Result struct {
	Push      *Push
	Record    *Record
	Duplicate bool
	// Publish diz se este envio deve disparar publicação: ramo publicado, sem exclusão de ramo.
	Publish    bool
	PusherName string // nome exibido: usuário do Craftero, ou o login do repositório
	External   bool   // a conta não corresponde a nenhum usuário do Craftero
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handle lê o aviso, registra o push (descarta entrega repetida) e escreve a auditoria `repo.push`.
func (s *Service) Handle(ctx context.Context, in Input) (*Result, error) {
	p, err := ParsePush(in.Provider, in.Body)
	if err != nil {
		return nil, err
	}
	delivery := in.DeliveryID
	if delivery == "" {
		sum := sha256.Sum256(in.Body)
		delivery = "body:" + hex.EncodeToString(sum[:8])
	}
	origin := OriginExternal
	if s.Bot != nil {
		if bot := s.Bot(ctx, in.OrgID, in.App); bot != "" && strings.EqualFold(bot, p.Pusher) {
			origin = OriginEditor
		}
	}
	var user *users.User
	switch {
	case origin == OriginEditor && s.Locks != nil:
		if ws, err := s.Apps.WorkspaceByApp(ctx, in.App.ID); err == nil {
			if h, err := s.Locks.HolderAt(ctx, ws.ID, s.now(), holderSlack); err == nil && h != nil {
				user, _ = s.Users.GetByID(ctx, in.OrgID, h.UserID)
			}
		}
	case p.PusherEmail != "":
		user, _ = s.Users.GetByEmail(ctx, in.OrgID, strings.ToLower(p.PusherEmail))
	}
	rec := &Record{
		OrgID: in.OrgID, AppID: in.App.ID, DeliveryID: delivery, Ref: p.Ref, Branch: p.Branch,
		PublishedBranch: p.Branch != "" && p.Branch == in.PublishedBranch, PusherLogin: p.Pusher, Origin: origin,
		AuthorName: p.AuthorName, AuthorEmail: p.AuthorEmail, CommitCount: p.Commits, HeadSHA: p.HeadSHA, HeadMessage: p.HeadMessage,
	}
	if user != nil {
		rec.PusherUserID = user.ID
	}
	if err := s.Repo.Insert(ctx, rec); err != nil {
		if err == ErrDuplicate {
			return &Result{Push: p, Duplicate: true}, nil
		}
		return nil, err
	}
	res := &Result{Push: p, Record: rec, Publish: rec.PublishedBranch && !p.Deleted, PusherName: p.Pusher, External: user == nil}
	if user != nil {
		res.PusherName = user.Name
		if res.PusherName == "" {
			res.PusherName = user.Email
		}
	}
	if s.Audit != nil {
		details := map[string]any{
			"pushId": rec.ID, "branch": p.Branch, "pusher": p.Pusher, "pusherUser": res.PusherName, "origin": origin, "commits": p.Commits,
			"sha": shortSHA(p.HeadSHA), "message": p.HeadMessage, "authorName": p.AuthorName, "authorEmail": p.AuthorEmail,
			"published": rec.PublishedBranch, "outsideCraftero": user == nil,
		}
		if p.Deleted {
			details["deleted"] = true
		}
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: in.OrgID, ActorID: rec.PusherUserID, Action: "repo.push", TargetType: "app", TargetID: in.App.ID, Details: details})
	}
	return res, nil
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// Name devolve o nome de quem fez um push (usuário do Craftero ou login do repositório), para o histórico de publicações.
func (s *Service) Name(ctx context.Context, appID, pushID string) string {
	rec, err := s.Repo.Get(ctx, appID, pushID)
	if err != nil {
		return ""
	}
	if rec.PusherUserID != "" {
		if u, err := s.Users.GetByID(ctx, rec.OrgID, rec.PusherUserID); err == nil {
			if u.Name != "" {
				return u.Name
			}
			return u.Email
		}
	}
	return rec.PusherLogin
}
