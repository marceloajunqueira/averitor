package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/users"
)

// AreasUsersAPI expõe áreas, membros e usuários (admin).
type AreasUsersAPI struct {
	Areas *areas.Service
	Users *users.Store
	Audit *audit.Recorder
}

type areaDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	Members int    `json:"members"`
	Apps    int    `json:"apps"`
}

type userDTO struct {
	ID          string   `json:"id"`
	Email       string   `json:"email"`
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	LastLoginAt string   `json:"lastLoginAt,omitempty"`
	AreaIDs     []string `json:"areaIds"`
	// AdminAreaIDs são as áreas em que a pessoa é admin de área (subconjunto de AreaIDs).
	AdminAreaIDs []string `json:"adminAreaIds"`
}

// Mount registra as rotas.
func (a *AreasUsersAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/areas", g.Manager(http.HandlerFunc(a.listAreas)))
	mux.Handle("POST /api/v1/areas", g.Admin(http.HandlerFunc(a.createArea)))
	mux.Handle("PUT /api/v1/areas/{id}/members/{userId}", g.Admin(http.HandlerFunc(a.addMember)))
	mux.Handle("DELETE /api/v1/areas/{id}/members/{userId}", g.Admin(http.HandlerFunc(a.removeMember)))
	mux.Handle("PUT /api/v1/areas/{id}/members/{userId}/admin", g.Admin(http.HandlerFunc(a.setMemberAdmin(true))))
	mux.Handle("DELETE /api/v1/areas/{id}/members/{userId}/admin", g.Admin(http.HandlerFunc(a.setMemberAdmin(false))))
	mux.Handle("GET /api/v1/users", g.Admin(http.HandlerFunc(a.listUsers)))
	mux.Handle("POST /api/v1/users", g.Admin(http.HandlerFunc(a.createUser)))
	mux.Handle("PATCH /api/v1/users/{id}", g.Admin(http.HandlerFunc(a.updateUser)))
}

func (a *AreasUsersAPI) listAreas(w http.ResponseWriter, r *http.Request) {
	list, err := a.Areas.Repo.List(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]areaDTO, 0, len(list))
	for _, ar := range list {
		if !canManageArea(r, ar.ID) {
			continue
		}
		m, err := a.Areas.Repo.Members(r.Context(), ar.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		names, err := a.Areas.Repo.AppNames(r.Context(), ar.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, areaDTO{ID: ar.ID, Name: ar.Name, Slug: ar.Slug, Members: len(m), Apps: len(names)})
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (a *AreasUsersAPI) createArea(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	ar, err := a.Areas.Create(r.Context(), orgOf(r), actorOf(r), in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, areaDTO{ID: ar.ID, Name: ar.Name, Slug: ar.Slug})
}

func (a *AreasUsersAPI) addMember(w http.ResponseWriter, r *http.Request) {
	if _, err := a.Users.GetByID(r.Context(), orgOf(r), r.PathValue("userId")); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.Areas.AddMember(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("userId")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setMemberAdmin faz de um membro da área admin de área (on) ou tira o papel (off).
func (a *AreasUsersAPI) setMemberAdmin(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := a.Areas.SetMemberAdmin(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("userId"), on); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *AreasUsersAPI) removeMember(w http.ResponseWriter, r *http.Request) {
	if err := a.Areas.RemoveMember(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), r.PathValue("userId")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AreasUsersAPI) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := a.Users.List(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]userDTO, 0, len(list))
	for _, u := range list {
		ars, err := a.Areas.Repo.ListForUser(r.Context(), orgOf(r), u.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		ids := make([]string, 0, len(ars))
		for _, ar := range ars {
			ids = append(ids, ar.ID)
		}
		adminIDs, err := a.Areas.Repo.AdminAreaIDs(r.Context(), orgOf(r), u.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, userDTO{ID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role, LastLoginAt: u.LastLoginAt, AreaIDs: ids, AdminAreaIDs: adminIDs})
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

// createUser cadastra uma pessoa pelo e-mail antes do primeiro acesso, para que o admin possa pô-la em áreas.
func (a *AreasUsersAPI) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	u, err := a.Users.Preregister(r.Context(), orgOf(r), in.Email, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "user.create", TargetType: "user", TargetID: u.ID, Details: map[string]any{"email": u.Email}})
	}
	apierr.WriteJSON(w, http.StatusCreated, userDTO{ID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role, AreaIDs: []string{}})
}

func (a *AreasUsersAPI) updateUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Users.SetRole(r.Context(), orgOf(r), r.PathValue("id"), in.Role); err != nil {
		if err == users.ErrBadRole {
			apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
			return
		}
		writeErr(w, err)
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "user.role", TargetType: "user", TargetID: r.PathValue("id"), Details: map[string]any{"role": in.Role}})
	}
	w.WriteHeader(http.StatusNoContent)
}
