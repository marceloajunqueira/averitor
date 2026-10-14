package areas

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/users"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Financeiro":          "financeiro",
		"  Gestão de Pessoas": "gestao-de-pessoas",
		"P&D / Inovação!!":    "p-d-inovacao",
		"Área 51":             "area-51",
		"---":                 "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestCreateListAndSlugUniqueness(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := NewRepo(d)
	ctx := context.Background()
	a, err := r.Create(ctx, org, "Financeiro")
	if err != nil || a.Slug != "financeiro" {
		t.Fatalf("Create: %v %+v", err, a)
	}
	if _, err := r.Create(ctx, org, "financeiro"); !errors.Is(err, ErrSlugTaken) {
		t.Fatalf("esperava ErrSlugTaken, veio %v", err)
	}
	if _, err := r.Create(ctx, org, "???"); err == nil {
		t.Fatal("nome sem letras deve falhar")
	}
	list, _ := r.List(ctx, org)
	if len(list) != 1 {
		t.Fatalf("List = %d", len(list))
	}
	if _, err := r.Get(ctx, org, "nao-existe"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get inexistente: %v", err)
	}
}

func TestMembersAndListForUser(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := NewRepo(d)
	ctx := context.Background()
	us := users.New(d)
	u1, _ := us.Create(ctx, org, "a@x.com", "", users.RoleUser)
	u2, _ := us.Create(ctx, org, "b@x.com", "", users.RoleUser)
	fin, _ := r.Create(ctx, org, "Financeiro")
	mkt, _ := r.Create(ctx, org, "Marketing")

	_ = r.AddMember(ctx, fin.ID, u1.ID)
	_ = r.AddMember(ctx, fin.ID, u1.ID) // idempotente
	_ = r.AddMember(ctx, mkt.ID, u1.ID)
	_ = r.AddMember(ctx, fin.ID, u2.ID)

	m, _ := r.Members(ctx, fin.ID)
	if len(m) != 2 {
		t.Fatalf("Members = %v", m)
	}
	areasOfU1, _ := r.ListForUser(ctx, org, u1.ID)
	names := []string{}
	for _, a := range areasOfU1 {
		names = append(names, a.Name)
	}
	if !reflect.DeepEqual(names, []string{"Financeiro", "Marketing"}) {
		t.Fatalf("ListForUser = %v", names)
	}
	_ = r.RemoveMember(ctx, fin.ID, u1.ID)
	if ok, _ := r.IsMember(ctx, fin.ID, u1.ID); ok {
		t.Fatal("membro removido ainda pertence")
	}
	if ok, _ := r.IsMember(ctx, fin.ID, u2.ID); !ok {
		t.Fatal("outro membro deve continuar")
	}
}

func TestDelete(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := NewRepo(d)
	ctx := context.Background()
	a, _ := r.Create(ctx, org, "Temp")
	if err := r.Delete(ctx, org, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, org, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("apagar de novo: %v", err)
	}
}

func TestAreaAdminFlag(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	r := NewRepo(d)
	ctx := context.Background()
	u, _ := users.New(d).Create(ctx, org, "a@x.com", "", users.RoleUser)
	fin, _ := r.Create(ctx, org, "Financeiro")
	mkt, _ := r.Create(ctx, org, "Marketing")
	_ = r.AddMember(ctx, fin.ID, u.ID)
	_ = r.AddMember(ctx, mkt.ID, u.ID)

	if ok, _ := r.IsAdmin(ctx, fin.ID, u.ID); ok {
		t.Fatal("membro novo não é admin da área")
	}
	if err := r.SetMemberAdmin(ctx, fin.ID, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if ids, _ := r.AdminAreaIDs(ctx, org, u.ID); !reflect.DeepEqual(ids, []string{fin.ID}) {
		t.Fatalf("AdminAreaIDs = %v", ids)
	}
	if ok, _ := r.IsAdmin(ctx, mkt.ID, u.ID); ok {
		t.Fatal("o papel vale só para a área marcada")
	}
	// quem sai da área perde o papel
	_ = r.RemoveMember(ctx, fin.ID, u.ID)
	if ids, _ := r.AdminAreaIDs(ctx, org, u.ID); len(ids) != 0 {
		t.Fatalf("depois de sair = %v", ids)
	}
	if err := r.SetMemberAdmin(ctx, fin.ID, u.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("quem não é membro: %v", err)
	}
}
