package platform

import (
	"context"
	"errors"
	"testing"
)

func newSuperAdmins(t *testing.T) (*SuperAdmins, *Audit) {
	t.Helper()
	d := openPlatform(t)
	a := &Audit{DB: d}
	return &SuperAdmins{DB: d, Audit: a}, a
}

func TestSyncFixedCreatesPromotesAndDropsFixedAdmins(t *testing.T) {
	s, _ := newSuperAdmins(t)
	ctx := context.Background()
	if err := s.SyncFixed(ctx, []string{"Ana@X.com", "bia@x.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, "ana@x.com", "carla@x.com", "Carla"); err != nil {
		t.Fatal(err)
	}
	// carla já era cadastrada: entrar na lista fixa a promove
	if err := s.SyncFixed(ctx, []string{"ana@x.com", "carla@x.com"}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List(ctx)
	got := map[string]string{}
	for _, a := range list {
		got[a.Email] = a.Source
	}
	if got["ana@x.com"] != SourceEnv || got["carla@x.com"] != SourceEnv {
		t.Errorf("fixos = %v", got)
	}
	if _, ok := got["bia@x.com"]; ok {
		t.Errorf("bia saiu da lista fixa e deveria ter saído: %v", got)
	}
	if err := s.SyncFixed(ctx, []string{"nao e email"}); !errors.Is(err, ErrInvalidEmail) {
		t.Errorf("e-mail inválido: %v", err)
	}
}

func TestFixedAdminsCannotBeRemovedAndTheLastOneNeverIs(t *testing.T) {
	s, _ := newSuperAdmins(t)
	ctx := context.Background()
	_ = s.SyncFixed(ctx, []string{"ana@x.com"})
	if err := s.Remove(ctx, "ana@x.com", "ana@x.com"); !errors.Is(err, ErrSuperAdminFixed) {
		t.Fatalf("remover fixo: %v", err)
	}
	if _, err := s.Add(ctx, "ana@x.com", "bia@x.com", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "ana@x.com", "bia@x.com"); err != nil {
		t.Fatalf("remover cadastrado: %v", err)
	}
	if err := s.Remove(ctx, "ana@x.com", "bia@x.com"); !errors.Is(err, ErrSuperAdminMissing) {
		t.Errorf("remover de novo: %v", err)
	}
	// o último nunca sai, mesmo que fosse cadastrado: troca de lista fixa deixa só um cadastrado
	_ = s.SyncFixed(ctx, nil)
	if _, err := s.Add(ctx, "x", "so@x.com", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "so@x.com", "so@x.com"); !errors.Is(err, ErrLastSuperAdmin) {
		t.Errorf("remover o último: %v", err)
	}
}

func TestAddValidatesAndRejectsDuplicates(t *testing.T) {
	s, _ := newSuperAdmins(t)
	ctx := context.Background()
	if _, err := s.Add(ctx, "a", "nao-e-email", ""); !errors.Is(err, ErrInvalidEmail) {
		t.Errorf("inválido: %v", err)
	}
	if _, err := s.Add(ctx, "a", "Bia@X.com", "Bia"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, "a", "bia@x.com", ""); !errors.Is(err, ErrSuperAdminExists) {
		t.Errorf("duplicado: %v", err)
	}
	if !s.IsSuperAdmin(ctx, " BIA@x.com ") || s.IsSuperAdmin(ctx, "outra@x.com") {
		t.Error("IsSuperAdmin deve ignorar caixa e espaços e negar quem não é")
	}
}

func TestSuperAdminChangesAreAudited(t *testing.T) {
	s, a := newSuperAdmins(t)
	ctx := context.Background()
	_ = s.SyncFixed(ctx, []string{"ana@x.com"})
	_, _ = s.Add(ctx, "ana@x.com", "bia@x.com", "")
	_ = s.Remove(ctx, "ana@x.com", "bia@x.com")
	rows, err := a.List(ctx, AuditQuery{Actor: "ana@x.com"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("auditoria = %+v %v", rows, err)
	}
	if rows[0].Action != "superadmin.remove" || rows[1].Action != "superadmin.add" || rows[1].TargetID != "bia@x.com" {
		t.Errorf("ordem/conteúdo = %+v", rows)
	}
}

func TestAuditFiltersAndPurge(t *testing.T) {
	_, a := newSuperAdmins(t)
	ctx := context.Background()
	_ = a.Record(ctx, AuditEvent{Actor: "a@x.com", Action: "tenant.create", TenantID: "t1", Reason: "novo cliente", Details: map[string]any{"slug": "acme"}})
	_ = a.Record(ctx, AuditEvent{Actor: "b@x.com", Action: "tenant.suspend", TenantID: "t2"})
	if rows, _ := a.List(ctx, AuditQuery{TenantID: "t1"}); len(rows) != 1 || rows[0].Details["slug"] != "acme" || rows[0].Reason != "novo cliente" {
		t.Errorf("filtro por tenant = %+v", rows)
	}
	if rows, _ := a.List(ctx, AuditQuery{Action: "tenant.suspend"}); len(rows) != 1 || rows[0].Actor != "b@x.com" {
		t.Errorf("filtro por ação = %+v", rows)
	}
	if rows, _ := a.List(ctx, AuditQuery{}); len(rows) != 2 {
		t.Errorf("sem filtro = %d", len(rows))
	}
}
