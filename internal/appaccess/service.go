package appaccess

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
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
	// External (opcional) diz se a proteção dos apps é feita fora do Averitor (GATEWAY_* ausentes): sem gateway, sem
	// visibilidade nem concessões, e o snapshot sai vazio.
	External func(ctx context.Context, orgID string) bool
	// OnChange (opcional) é chamado depois de gravar uma política, para sincronizar com o provedor de acesso.
	OnChange func(orgID, appID string)
	// ProviderName (opcional) diz quem controla o acesso: "cloudflare", "gateway" ou "" se ninguém.
	ProviderName func(ctx context.Context, orgID string) string
	// Reserved (multi-tenant) devolve os hosts de portal (central e tenants), que nenhum app pode ocupar; OnConflict (opcional)
	// é avisado de cada rota descartada por conflito de host.
	Reserved   func(ctx context.Context) map[string]bool
	OnConflict func(host, tenantA, tenantB string)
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

// Authorize diz se o e-mail pode acessar o app protegido, segundo a política dele (administradores sempre entram).
func (s *Service) Authorize(ctx context.Context, orgID string, app *apps.App, email string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false, nil
	}
	all, err := s.Desired(ctx, orgID)
	if err != nil {
		return false, err
	}
	d := all[app.ID]
	if d == nil || d.Policy.Mode == ModePublic {
		return d != nil, nil
	}
	i := sort.SearchStrings(d.Emails, email)
	if i < len(d.Emails) && d.Emails[i] == email {
		return true, nil
	}
	return d.Policy.Mode == ModeDomain && EmailInDomains(email, d.Domains), nil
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

// Snapshot calcula o acesso de todos os apps com visibilidade protegida ou pública (os não gerenciados ficam de fora) e
// o ETag. A versão sobe quando o conteúdo muda.
func (s *Service) Snapshot(ctx context.Context, orgID string) (*gateway.Snapshot, string, error) {
	snap, err := s.build(ctx, orgID)
	if err != nil {
		return nil, "", err
	}
	return s.stamp(snap)
}

// stamp calcula o ETag e sobe a versão quando o conteúdo mudou.
func (s *Service) stamp(snap *gateway.Snapshot) (*gateway.Snapshot, string, error) {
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

func (s *Service) build(ctx context.Context, orgID string) (*gateway.Snapshot, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	st := settings.Defaults()
	if s.Settings != nil {
		if v, err := s.Settings.Get(ctx, orgID); err == nil {
			st = *v
		}
	}
	desired, err := s.Desired(ctx, orgID)
	if err != nil {
		return nil, err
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
		if d := desired[a.ID]; a.Visibility == apps.VisibilityProtected && d != nil {
			r.Emails, r.Domains = d.Emails, d.Domains
		}
		snap.Routes[host] = r
	}
	return snap, nil
}

// TenantRoute é um tenant que entra no snapshot unido (multi-tenant).
type TenantRoute struct {
	ID        string
	Suspended bool
	// Console é o endereço do portal do tenant, onde a pessoa faz o login dos apps dele.
	Console string
}

// SnapshotAll une o acesso dos apps de todos os tenants e os hosts de portal (central e tenants) num snapshot só; a versão
// sobe quando muda qualquer tenant. O host de um app nunca pode ser o de um portal (Reserved) nem o de um app de outro tenant:
// em ambos os casos a rota é descartada (nos dois tenants, quando o conflito é entre apps) e OnConflict é avisado, para um tenant
// não sequestrar o tráfego de outro nem da central.
func (s *Service) SnapshotAll(ctx context.Context, tenants []TenantRoute, portals map[string]gateway.PortalRoute) (*gateway.Snapshot, string, error) {
	all := &gateway.Snapshot{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Routes: map[string]gateway.Route{}, Portals: portals}
	var reserved map[string]bool
	if s.Reserved != nil {
		reserved = s.Reserved(ctx)
	}
	conflicts := map[string]bool{}
	for _, t := range tenants {
		tctx := orgctx.With(ctx, t.ID)
		snap, err := s.build(tctx, t.ID)
		if err != nil {
			return nil, "", err
		}
		if all.SessionHours == 0 || (all.SessionHours > snap.SessionHours && snap.SessionHours > 0) {
			all.SessionHours = snap.SessionHours
		}
		if all.RevocationMinutes == 0 || (all.RevocationMinutes > snap.RevocationMinutes && snap.RevocationMinutes > 0) {
			all.RevocationMinutes = snap.RevocationMinutes
		}
		for host, r := range snap.Routes {
			if reserved[host] {
				s.conflict(host, t.ID, "portal")
				continue
			}
			if prev, dup := all.Routes[host]; dup {
				conflicts[host] = true
				s.conflict(host, prev.TenantID, t.ID)
				continue
			}
			r.TenantID, r.Suspended, r.Console = t.ID, t.Suspended, t.Console
			all.Routes[host] = r
		}
	}
	for host := range conflicts {
		delete(all.Routes, host)
	}
	return s.stamp(all)
}

func (s *Service) conflict(host string, a, b string) {
	if s.OnConflict != nil {
		s.OnConflict(host, a, b)
	}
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
	return s.WaitFor(ctx, func(c context.Context) (*gateway.Snapshot, string, error) { return s.Snapshot(c, orgID) }, etag, wait)
}

// WaitFor é o *long poll* sobre qualquer fonte de snapshot (um tenant ou a união de todos).
func (s *Service) WaitFor(ctx context.Context, fetch func(context.Context) (*gateway.Snapshot, string, error), etag string, wait time.Duration) (snap *gateway.Snapshot, tag string, changed bool, err error) {
	every := s.PollEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		snap, tag, err = fetch(ctx)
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
