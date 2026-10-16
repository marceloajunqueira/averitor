package appaccess

import (
	"context"
	"sort"
	"strings"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/users"
)

// Modos de acesso de um app: áreas escolhidas, e-mails específicos, qualquer pessoa dos domínios do login dos apps ou
// público (sem login). Domínio e público só o administrador define.
const (
	ModeAreas  = "areas"
	ModeEmails = "emails"
	ModeDomain = "domain"
	ModePublic = "public"
)

// MaxEmails limita a lista de e-mails de um app.
const MaxEmails = 500

// Policy é a política de acesso de um app. Administradores sempre entram nos apps protegidos.
type Policy struct {
	Mode    string   `json:"mode"`
	AreaIDs []string `json:"areaIds"`
	Emails  []string `json:"emails"`
}

// AppAccess é a política de um app com a lista de e-mails que ela libera (vazia no modo público) e, no modo domínio,
// os domínios cujas pessoas também entram.
type AppAccess struct {
	App     *apps.App
	Policy  Policy
	Emails  []string
	Domains []string
}

// PolicyOf monta a política a partir do que está gravado (sem escolha de áreas, vale a área do app).
func PolicyOf(app *apps.App, areaIDs, emails []string) Policy {
	p := Policy{Mode: app.AccessMode, AreaIDs: areaIDs, Emails: emails}
	if app.Visibility == apps.VisibilityPublic {
		p.Mode = ModePublic
	}
	if p.Mode != ModeEmails && p.Mode != ModeDomain && p.Mode != ModePublic {
		p.Mode = ModeAreas
	}
	if len(p.AreaIDs) == 0 {
		p.AreaIDs = []string{app.AreaID}
	}
	sort.Strings(p.AreaIDs)
	sort.Strings(p.Emails)
	if p.Emails == nil {
		p.Emails = []string{}
	}
	return p
}

// Desired calcula, para todos os apps gerenciados da organização (protegidos ou públicos), a política e quem ela libera.
func (s *Service) Desired(ctx context.Context, orgID string) (map[string]*AppAccess, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	admins, err := s.emails(ctx, `SELECT email FROM users WHERE org_id = ? AND role = 'admin'`, orgID)
	if err != nil {
		return nil, err
	}
	members, err := s.membersByArea(ctx, orgID)
	if err != nil {
		return nil, err
	}
	grants, err := s.Repo.ByOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	areaRows, err := s.Repo.AreasByOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	var domains []string
	domainsLoaded := false
	out := make(map[string]*AppAccess, len(list))
	for i := range list {
		a := &list[i]
		if a.Visibility != apps.VisibilityProtected && a.Visibility != apps.VisibilityPublic {
			continue
		}
		p := PolicyOf(a, areaRows[a.ID], append([]string(nil), grants[a.ID]...))
		d := &AppAccess{App: a, Policy: p}
		if p.Mode != ModePublic {
			set := map[string]struct{}{}
			add := func(list []string) {
				for _, e := range list {
					set[strings.ToLower(e)] = struct{}{}
				}
			}
			add(admins)
			switch p.Mode {
			case ModeAreas:
				for _, id := range p.AreaIDs {
					add(members[id])
				}
			case ModeEmails:
				add(p.Emails)
			case ModeDomain:
				if !domainsLoaded {
					if domains, err = s.loginDomains(ctx, orgID); err != nil {
						return nil, err
					}
					domainsLoaded = true
				}
				d.Domains = domains // sem domínios no login, só os administradores entram
			}
			d.Emails = make([]string, 0, len(set))
			for e := range set {
				d.Emails = append(d.Emails, e)
			}
			sort.Strings(d.Emails)
		}
		out[a.ID] = d
	}
	return out, nil
}

// loginDomains devolve os domínios de e-mail do login dos apps, em minúsculas e sem "@" (vazio = login sem domínios).
func (s *Service) loginDomains(ctx context.Context, orgID string) ([]string, error) {
	if s.Domains == nil {
		return nil, nil
	}
	raw, err := s.Domains(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw))
	for _, d := range raw {
		if d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@")); d != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// EmailInDomains diz se o e-mail é de um dos domínios (igualdade exata: subdomínio não vale, como no login).
func EmailInDomains(email string, domains []string) bool {
	at := strings.LastIndexByte(email, '@')
	if at < 0 || at == len(email)-1 {
		return false
	}
	d := strings.ToLower(email[at+1:])
	for _, a := range domains {
		if d == a {
			return true
		}
	}
	return false
}

// PolicyInput é o que a pessoa envia ao salvar o acesso de um app.
type PolicyInput struct {
	Mode    string
	AreaIDs []string
	Emails  []string
	Confirm bool // confirma tornar o app público
}

// AreaOption é uma área que a tela oferece, com a indicação de poder ou não mexer nela.
type AreaOption struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
	Locked   bool   `json:"locked"` // a pessoa não faz parte da área e não pode escolher nem tirar
}

// SyncView é o estado da sincronização com o provedor de acesso.
type SyncView struct {
	State    string `json:"state"` // synced, pending ou error
	Error    string `json:"error,omitempty"`
	SyncedAt string `json:"syncedAt,omitempty"`
}

// View é o que a tela de acesso mostra.
type View struct {
	External        bool         `json:"external"`
	Provider        string       `json:"provider"` // cloudflare, gateway ou vazio
	Mode            string       `json:"mode"`
	Areas           []AreaOption `json:"areas"`
	Emails          []string     `json:"emails"`
	CanPublic       bool         `json:"canPublic"`
	Members         int          `json:"members"`
	Domains         []string     `json:"domains"`         // domínios do login dos apps (vazio = o modo domínio não existe)
	CanDomain       bool         `json:"canDomain"`       // o modo domínio está disponível para quem vê a tela
	LoginConfigured bool         `json:"loginConfigured"` // só vale com o gateway
	Sync            *SyncView    `json:"sync,omitempty"`
}

func (s *Service) providerName(ctx context.Context, orgID string) string {
	if s.ProviderName == nil {
		return ""
	}
	return s.ProviderName(ctx, orgID)
}

func (s *Service) userAreas(ctx context.Context, orgID string, u *users.User) (map[string]bool, error) {
	list, err := s.Areas.ListForUser(ctx, orgID, u.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, a := range list {
		out[a.ID] = true
	}
	return out, nil
}

// Access devolve a política do app e o que a pessoa pode mexer.
func (s *Service) Access(ctx context.Context, orgID string, actor *users.User, app *apps.App) (*View, error) {
	grants, err := s.Repo.ByOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	areaRows, err := s.Repo.AreasByOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	pol := PolicyOf(app, areaRows[app.ID], append([]string(nil), grants[app.ID]...))
	if app.Visibility == apps.VisibilityUnmanaged {
		pol.Mode = ModeAreas
	}
	all, err := s.Areas.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	mine, err := s.userAreas(ctx, orgID, actor)
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, id := range pol.AreaIDs {
		selected[id] = true
	}
	admin := actor.Role == users.RoleAdmin
	domains, err := s.loginDomains(ctx, orgID)
	if err != nil {
		return nil, err
	}
	v := &View{Domains: domains, CanDomain: admin && len(domains) > 0, External: s.external(ctx, orgID), Provider: s.providerName(ctx, orgID), Mode: pol.Mode, Emails: pol.Emails,
		CanPublic: admin, LoginConfigured: s.loginConfigured(ctx, orgID), Areas: []AreaOption{}}
	for _, a := range all {
		if !admin && !mine[a.ID] && !selected[a.ID] {
			continue // quem não é da área nem a vê, a menos que o app já a use
		}
		v.Areas = append(v.Areas, AreaOption{ID: a.ID, Name: a.Name, Selected: selected[a.ID], Locked: !admin && !mine[a.ID]})
	}
	for _, id := range pol.AreaIDs {
		if m, err := s.Areas.Members(ctx, id); err == nil {
			v.Members += len(m)
		}
	}
	return v, nil
}

func (s *Service) loginConfigured(ctx context.Context, orgID string) bool {
	return s.LoginConfigured != nil && s.LoginConfigured(ctx, orgID)
}

func (s *Service) external(ctx context.Context, orgID string) bool {
	return s.External != nil && s.External(ctx, orgID)
}

// SetPolicy grava a política do app. Público só o administrador define (e com confirmação); quem não é administrador só
// escolhe ou tira áreas das quais faz parte.
func (s *Service) SetPolicy(ctx context.Context, orgID string, actor *users.User, app *apps.App, in PolicyInput) error {
	if s.external(ctx, orgID) {
		return ErrExternalMode
	}
	admin := actor.Role == users.RoleAdmin
	switch in.Mode {
	case ModeAreas, ModeEmails:
	case ModeDomain:
		if !admin {
			return ErrDomainAdminOnly
		}
		domains, err := s.loginDomains(ctx, orgID)
		if err != nil {
			return err
		}
		if len(domains) == 0 {
			return ErrNoDomains
		}
	case ModePublic:
		if !admin {
			return ErrPublicAdminOnly
		}
		if !in.Confirm {
			return ErrPublicNeedsConfirm
		}
	default:
		return ErrBadMode
	}

	emails := make([]string, 0, len(in.Emails))
	seen := map[string]bool{}
	for _, raw := range in.Emails {
		e, err := NormalizeEmail(raw)
		if err != nil {
			return err
		}
		if seen[e] {
			continue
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
		seen[e] = true
		emails = append(emails, e)
	}
	if len(emails) > MaxEmails {
		return ErrTooManyEmails
	}

	areaRows, err := s.Repo.AreasByOrg(ctx, orgID)
	if err != nil {
		return err
	}
	current := map[string]bool{}
	for _, id := range PolicyOf(app, areaRows[app.ID], nil).AreaIDs {
		current[id] = true
	}
	want := map[string]bool{}
	for _, id := range in.AreaIDs {
		if _, err := s.Areas.Get(ctx, orgID, id); err != nil {
			return ErrAreaInvalid
		}
		want[id] = true
	}
	if len(want) == 0 {
		return ErrNoAreas
	}
	if !admin {
		mine, err := s.userAreas(ctx, orgID, actor)
		if err != nil {
			return err
		}
		for id := range want {
			if !current[id] && !mine[id] {
				return ErrAreaNotAllowed
			}
		}
		for id := range current {
			if !want[id] && !mine[id] {
				return ErrAreaNotAllowed
			}
		}
	}
	areaIDs := make([]string, 0, len(want))
	for id := range want {
		areaIDs = append(areaIDs, id)
	}
	sort.Strings(areaIDs)

	vis, mode := apps.VisibilityProtected, in.Mode
	if in.Mode == ModePublic {
		vis, mode = apps.VisibilityPublic, app.AccessMode
		if mode == "" {
			mode = apps.AccessAreas
		}
	}
	before := PolicyOf(app, areaRows[app.ID], nil)
	added, removed, err := s.Repo.Save(ctx, orgID, app.ID, actor.ID, Saved{Visibility: vis, Mode: mode, AreaIDs: areaIDs, Emails: emails})
	if err != nil {
		return err
	}
	if app.Visibility != vis {
		s.record(ctx, orgID, actor.ID, "app.visibility", app.ID, map[string]any{"from": app.Visibility, "to": vis})
	}
	if before.Mode != in.Mode || strings.Join(before.AreaIDs, ",") != strings.Join(areaIDs, ",") {
		s.record(ctx, orgID, actor.ID, "app.access.policy", app.ID, map[string]any{"mode": in.Mode, "areaIds": areaIDs})
	}
	for _, e := range added {
		s.record(ctx, orgID, actor.ID, "app.access.grant", app.ID, map[string]any{"email": e})
	}
	for _, e := range removed {
		s.record(ctx, orgID, actor.ID, "app.access.revoke", app.ID, map[string]any{"email": e})
	}
	if s.OnChange != nil {
		s.OnChange(orgID, app.ID)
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
