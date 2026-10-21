package users

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
)

func setup(t *testing.T) (*Store, string) {
	t.Helper()
	d := dbtest.Open(t)
	return New(d), dbtest.SeedOrg(t, d)
}

func TestLastAdminCannotBeDemoted(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	a, _ := s.EnsureBootstrapAdmin(ctx, org, "Admin@Acme.com")
	if err := s.SetRole(ctx, org, a.ID, RoleUser); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("esperava ErrLastAdmin, veio %v", err)
	}
	b, _ := s.Create(ctx, org, "b@acme.com", "B", RoleUser)
	if err := s.SetRole(ctx, org, b.ID, RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRole(ctx, org, a.ID, RoleUser); err != nil {
		t.Fatalf("com dois admins o rebaixamento deve funcionar: %v", err)
	}
	if err := s.SetRole(ctx, org, b.ID, RoleUser); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("o último admin voltou a ser protegido: %v", err)
	}
}

func TestSetRoleValidation(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	u, _ := s.Create(ctx, org, "u@acme.com", "", RoleUser)
	if err := s.SetRole(ctx, org, u.ID, "root"); !errors.Is(err, ErrBadRole) {
		t.Fatalf("perfil inválido deve falhar: %v", err)
	}
	if err := s.SetRole(ctx, org, "nao-existe", RoleAdmin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("usuário inexistente: %v", err)
	}
}

func TestBootstrapAdminIsIdempotent(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	a, err := s.EnsureBootstrapAdmin(ctx, org, "admin@acme.com")
	if err != nil || a.Role != RoleAdmin {
		t.Fatalf("EnsureBootstrapAdmin: %v %+v", err, a)
	}
	b, _ := s.EnsureBootstrapAdmin(ctx, org, "ADMIN@acme.com")
	if b.ID != a.ID {
		t.Fatal("deve reutilizar o mesmo usuário")
	}
	list, _ := s.List(ctx, org)
	if len(list) != 1 {
		t.Fatalf("esperava 1 usuário, tem %d", len(list))
	}
}

func TestPreregisterThenLoginReusesTheUser(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	pre, err := s.Preregister(ctx, org, " Joao@Acme.com ", " João ")
	if err != nil || pre.Role != RoleUser || pre.Email != "joao@acme.com" || pre.Name != "João" || pre.LastLoginAt != "" {
		t.Fatalf("pré-cadastro: %v %+v", err, pre)
	}
	if _, err := s.Preregister(ctx, org, "JOAO@acme.com", ""); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("e-mail repetido: %v", err)
	}
	for _, bad := range []string{"", "sem-arroba", "a@b", "a b@c.com", "a@b@c.com"} {
		if _, err := s.Preregister(ctx, org, bad, ""); !errors.Is(err, ErrBadEmail) {
			t.Errorf("%q deveria ser recusado: %v", bad, err)
		}
	}
	login, err := s.UpsertLogin(ctx, org, "joao@acme.com", "", "admin@acme.com")
	if err != nil || login.ID != pre.ID || login.Name != "João" || login.LastLoginAt == "" {
		t.Fatalf("o primeiro login deve reaproveitar o cadastro: %v %+v", err, login)
	}
}

func TestUpsertLoginCreatesUserWithoutAreasAndPromotesBootstrap(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	u, err := s.UpsertLogin(ctx, org, "Maria@Acme.com", "Maria", "admin@acme.com")
	if err != nil || u.Role != RoleUser || u.Email != "maria@acme.com" || u.LastLoginAt == "" {
		t.Fatalf("primeiro login: %v %+v", err, u)
	}
	again, _ := s.UpsertLogin(ctx, org, "maria@acme.com", "", "admin@acme.com")
	if again.ID != u.ID || again.Name != "Maria" {
		t.Fatalf("segundo login deve reutilizar e manter o nome: %+v", again)
	}
	adm, _ := s.UpsertLogin(ctx, org, "admin@acme.com", "Chefe", "admin@acme.com")
	if adm.Role != RoleAdmin {
		t.Fatalf("e-mail da instalação deve entrar como admin: %+v", adm)
	}
}

func TestSupportUserIsHiddenFromPeopleAndNeverCountsAsTheLastAdmin(t *testing.T) {
	s, org := setup(t)
	ctx := context.Background()
	admin, _ := s.EnsureBootstrapAdmin(ctx, org, "admin@acme.com")
	sup, err := s.EnsureSupport(ctx, org)
	if err != nil || sup.Kind != KindSupport || sup.Role != RoleAdmin || sup.Name != SupportName {
		t.Fatalf("EnsureSupport = %+v %v", sup, err)
	}
	again, _ := s.EnsureSupport(ctx, org)
	if again.ID != sup.ID {
		t.Error("o usuário virtual do suporte deve ser um só por tenant")
	}
	list, _ := s.List(ctx, org)
	if len(list) != 1 || list[0].ID != admin.ID {
		t.Errorf("a lista de pessoas não pode trazer o suporte: %+v", list)
	}
	if err := s.SetRole(ctx, org, admin.ID, RoleUser); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("o suporte não conta como admin do tenant: %v", err)
	}
}
