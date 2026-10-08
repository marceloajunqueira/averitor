package appaccess

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/gateway"
	"github.com/craftero/craftero/internal/settings"
	"github.com/craftero/craftero/internal/users"
)

// Service decide e registra o acesso aos apps publicados.
type Service struct {
	Repo     *Repo
	DB       *db.DB
	Apps     *apps.Repo
	Areas    *areas.Repo
	Users    *users.Store
	Settings *settings.Service
	Audit    *audit.Recorder
	// Domains devolve os domínios de e-mail autorizados no login dos apps (vazio = qualquer); LoginConfigured diz se há login
	// dos apps escolhido e ativo.
	Domains         func(ctx context.Context, orgID string) ([]string, error)
	LoginConfigured func(ctx context.Context, orgID string) bool
	// Upstream devolve o endereço por onde o destino de publicação recebe o tráfego do app ("" = o gateway não encaminha).
	Upstream func(ctx context.Context, orgID string, app *apps.App) string
	// External (opcional) diz se a proteção dos apps é feita fora do Craftero (CRAFTERO_GATEWAY_* ausentes): sem gateway, sem
	// visibilidade nem concessões, e o snapshot sai vazio.
	External func(ctx context.Context, orgID string) bool
	// PollEvery é de quanto em quanto tempo a espera longa do snapshot reavalia o acesso (padrão 2 s).
	PollEvery time.Duration

	mu      sync.Mutex
	version int64
	lastTag string
}

func (s *Service) record(ctx context.Context, orgID, actorID, action, appID string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: action, TargetType: "app", TargetID: appID, Details: details})
	}
}

// Authorize diz se o e-mail pode acessar o app: admin, membro da área do app ou pessoa com concessão.
func (s *Service) Authorize(ctx context.Context, orgID string, app *apps.App, email string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false, nil
	}
	u, err := s.Users.GetByEmail(ctx, orgID, email)
	switch {
	case err == nil:
		if u.Role == users.RoleAdmin {
			return true, nil
		}
		if ok, err := s.Areas.IsMember(ctx, app.AreaID, u.ID); err != nil || ok {
			return ok, err
		}
	case errors.Is(err, users.ErrNotFound):
	default:
		return false, err
	}
	return s.Repo.Has(ctx, app.ID, email)
}

// AppByHost acha o app do host (de PublicURL) na organização.
func (s *Service) AppByHost(ctx context.Context, orgID, host string) (*apps.App, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if gateway.HostOf(list[i].PublicURL) == host && host != "" {
			return &list[i], nil
		}
	}
	return nil, apps.ErrNotFound
}

func (s *Service) external(ctx context.Context, orgID string) bool {
	return s.External != nil && s.External(ctx, orgID)
}

// View é o que a tela de acesso mostra.
type View struct {
	External        bool    `json:"external"`
	Visibility      string  `json:"visibility"`
	Grants          []Grant `json:"grants"`
	Members         int     `json:"members"`
	LoginConfigured bool    `json:"loginConfigured"`
}

// Access devolve a visibilidade, as concessões e quantos membros a área tem.
func (s *Service) Access(ctx context.Context, orgID string, app *apps.App) (*View, error) {
	grants, err := s.Repo.List(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	members, err := s.Areas.Members(ctx, app.AreaID)
	if err != nil {
		return nil, err
	}
	return &View{External: s.external(ctx, orgID), Visibility: app.Visibility, Grants: grants, Members: len(members), LoginConfigured: s.loginConfigured(ctx, orgID)}, nil
}

func (s *Service) loginConfigured(ctx context.Context, orgID string) bool {
	return s.LoginConfigured != nil && s.LoginConfigured(ctx, orgID)
}

// SetVisibility troca a visibilidade. "public" exige confirm; "unmanaged" não é aceito como destino.
func (s *Service) SetVisibility(ctx context.Context, orgID, actorID string, app *apps.App, vis string, confirm bool) error {
	if s.external(ctx, orgID) {
		return ErrExternalMode
	}
	switch vis {
	case apps.VisibilityProtected:
	case apps.VisibilityPublic:
		if !confirm {
			return ErrPublicNeedsConfirm
		}
	default:
		return ErrBadVisibility
	}
	if app.Visibility == vis {
		return nil
	}
	if err := s.Apps.SetVisibility(ctx, app.ID, vis); err != nil {
		return err
	}
	s.record(ctx, orgID, actorID, "app.visibility", app.ID, map[string]any{"from": app.Visibility, "to": vis})
	return nil
}

// Grant concede o acesso ao e-mail. O domínio precisa estar entre os autorizados do login dos apps (se houver lista).
func (s *Service) Grant(ctx context.Context, orgID, actorID string, app *apps.App, email string) error {
	if s.external(ctx, orgID) {
		return ErrExternalMode
	}
	e, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	if s.Domains != nil {
		domains, err := s.Domains(ctx, orgID)
		if err != nil {
			return err
		}
		if len(domains) > 0 && !domainIn(e, domains) {
			return ErrDomainNotAllowed
		}
	}
	added, err := s.Repo.Add(ctx, orgID, app.ID, e, actorID)
	if err != nil {
		return err
	}
	if added {
		s.record(ctx, orgID, actorID, "app.access.grant", app.ID, map[string]any{"email": e})
	}
	return nil
}

func domainIn(email string, domains []string) bool {
	at := strings.LastIndexByte(email, '@')
	d := email[at+1:]
	for _, a := range domains {
		a = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "@"))
		if d == a || strings.HasSuffix(d, "."+a) {
			return true
		}
	}
	return false
}

// Revoke retira a concessão.
func (s *Service) Revoke(ctx context.Context, orgID, actorID string, app *apps.App, email string) error {
	e, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	removed, err := s.Repo.Remove(ctx, app.ID, e)
	if err != nil {
		return err
	}
	if !removed {
		return ErrGrantNotFound
	}
	s.record(ctx, orgID, actorID, "app.access.revoke", app.ID, map[string]any{"email": e})
	return nil
}

// Snapshot calcula o acesso de todos os apps com visibilidade protegida ou pública (os não gerenciados ficam de fora) e
// o ETag. A versão sobe quando o conteúdo muda.
func (s *Service) Snapshot(ctx context.Context, orgID string) (*gateway.Snapshot, string, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, "", err
	}
	st := settings.Defaults()
	if s.Settings != nil {
		if v, err := s.Settings.Get(ctx, orgID); err == nil {
			st = *v
		}
	}
	admins, err := s.emails(ctx, `SELECT email FROM users WHERE org_id = ? AND role = 'admin'`, orgID)
	if err != nil {
		return nil, "", err
	}
	members, err := s.membersByArea(ctx, orgID)
	if err != nil {
		return nil, "", err
	}
	grants, err := s.Repo.ByOrg(ctx, orgID)
	if err != nil {
		return nil, "", err
	}
	if s.external(ctx, orgID) {
		list = nil
	}
	snap := &gateway.Snapshot{GeneratedAt: time.Now().UTC().Format(time.RFC3339), SessionHours: st.AppSessionHours,
		RevocationMinutes: st.RevocationMinutes, Routes: map[string]gateway.Route{}}
	for i := range list {
		a := &list[i]
		host := gateway.HostOf(a.PublicURL)
		if host == "" || (a.Visibility != apps.VisibilityProtected && a.Visibility != apps.VisibilityPublic) {
			continue
		}
		up := ""
		if s.Upstream != nil {
			up = s.Upstream(ctx, orgID, a)
		}
		if up == "" {
			continue
		}
		r := gateway.Route{AppID: a.ID, Visibility: a.Visibility, Upstream: up}
		if a.Visibility == apps.VisibilityProtected {
			set := map[string]struct{}{}
			for _, list := range [][]string{admins, members[a.AreaID], grants[a.ID]} {
				for _, e := range list {
					set[strings.ToLower(e)] = struct{}{}
				}
			}
			r.Emails = make([]string, 0, len(set))
			for e := range set {
				r.Emails = append(r.Emails, e)
			}
			sort.Strings(r.Emails)
		}
		snap.Routes[host] = r
	}
	tag := gateway.ETagOf(snap)
	s.mu.Lock()
	if tag != s.lastTag {
		s.version++
		s.lastTag = tag
	}
	snap.Version = s.version
	s.mu.Unlock()
	return snap, tag, nil
}

func (s *Service) emails(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.DB.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) membersByArea(ctx context.Context, orgID string) (map[string][]string, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT am.area_id, u.email FROM area_members am JOIN users u ON u.id = am.user_id WHERE u.org_id = ?`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var area, e string
		if err := rows.Scan(&area, &e); err != nil {
			return nil, err
		}
		out[area] = append(out[area], e)
	}
	return out, rows.Err()
}

// Wait devolve o snapshot assim que o ETag for diferente de etag, ou o mesmo ETag (changed=false) depois de wait. Sem etag,
// responde na hora.
func (s *Service) Wait(ctx context.Context, orgID, etag string, wait time.Duration) (snap *gateway.Snapshot, tag string, changed bool, err error) {
	every := s.PollEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		snap, tag, err = s.Snapshot(ctx, orgID)
		if err != nil || etag == "" || tag != etag {
			return snap, tag, err == nil, err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return snap, tag, false, nil
		}
		if left > every {
			left = every
		}
		select {
		case <-ctx.Done():
			return snap, tag, false, ctx.Err()
		case <-time.After(left):
		}
	}
}
