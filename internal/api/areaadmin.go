package api

import (
	"context"
	"net/http"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/users"
)

type areaScopeKey struct{}

// areaGuard decide o que o admin de área pode administrar: só as áreas em que ele é admin de área. O admin da
// organização passa sempre. Sem Areas (ou Apps, nas rotas de um app) ninguém além do admin passa.
type areaGuard struct {
	Areas *areas.Repo
	Apps  *apps.Repo
}

// scope carrega as áreas administradas pela pessoa e as guarda no contexto; ok=false já respondeu o erro.
func (g *areaGuard) scope(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return r, false
	}
	if u.Role == users.RoleAdmin {
		return r, true
	}
	if g.Areas == nil {
		apierr.Write(w, apierr.Forbidden())
		return r, false
	}
	ids, err := g.Areas.AdminAreaIDs(r.Context(), u.OrgID, u.ID)
	if err != nil {
		writeErr(w, err)
		return r, false
	}
	if len(ids) == 0 {
		apierr.Write(w, apierr.Forbidden())
		return r, false
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return r.WithContext(context.WithValue(r.Context(), areaScopeKey{}, set)), true
}

// manager deixa passar o admin e quem é admin de alguma área; o handler filtra pelo que a pessoa pode ver.
func (g *areaGuard) manager(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, ok := g.scope(w, r)
		if !ok {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// appManager é o manager das rotas de um app ({id}): o app precisa ser de uma área que a pessoa administra.
func (g *areaGuard) appManager(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, ok := g.scope(w, r)
		if !ok {
			return
		}
		if u, _ := auth.FromContext(r.Context()); u.Role != users.RoleAdmin {
			if g.Apps == nil {
				apierr.Write(w, apierr.Forbidden())
				return
			}
			app, err := g.Apps.Get(r.Context(), u.OrgID, r.PathValue("id"))
			if err != nil || !canManageArea(r, app.AreaID) {
				apierr.Write(w, apierr.Forbidden()) // não revela se o app existe
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isOrgAdmin diz se quem faz a requisição é admin da organização.
func isOrgAdmin(r *http.Request) bool {
	u, ok := auth.FromContext(r.Context())
	return ok && u.Role == users.RoleAdmin
}

// canManageArea diz se a pessoa administra a área: admin da organização ou admin dessa área.
func canManageArea(r *http.Request, areaID string) bool {
	if isOrgAdmin(r) {
		return true
	}
	set, _ := r.Context().Value(areaScopeKey{}).(map[string]bool)
	return set[areaID]
}

// managedAreaIDs devolve as áreas que o admin de área administra; all=true para o admin da organização.
func managedAreaIDs(r *http.Request) (ids []string, all bool) {
	if isOrgAdmin(r) {
		return nil, true
	}
	set, _ := r.Context().Value(areaScopeKey{}).(map[string]bool)
	for id := range set {
		ids = append(ids, id)
	}
	return ids, false
}
