package platform

import (
	"context"
	"errors"
	"testing"
)

type fakeChooser struct {
	suggest string
	valid   map[string]bool
}

func (f fakeChooser) Suggest(context.Context) (string, error) { return f.suggest, nil }
func (f fakeChooser) Valid(_ context.Context, id string) error {
	if !f.valid[id] {
		return errors.New("não aceita")
	}
	return nil
}

func (e *tenantEnv) createOn(t *testing.T, slug, host string) (*Tenant, error) {
	t.Helper()
	tn, _, err := e.t.Create(context.Background(), "ana@x.com", CreateInput{Name: "Empresa " + slug, Slug: slug, AdminEmails: []string{"a@" + slug + ".com"}, HostID: host})
	return tn, err
}

func TestCreateWithAServerValidatesItAndRecordsIt(t *testing.T) {
	e := newTenantEnv(t)
	e.t.Servers = fakeChooser{suggest: "vps-1", valid: map[string]bool{"vps-1": true, "vps-2": true, "local": true}}
	tn, err := e.createOn(t, "acme", "vps-2")
	if err != nil || tn.HostID != "vps-2" {
		t.Fatalf("Create = %+v %v", tn, err)
	}
	got, _ := e.t.Get(context.Background(), tn.ID)
	if got.HostID != "vps-2" {
		t.Fatalf("o servidor não foi gravado: %+v", got)
	}
	if tn, err := e.createOn(t, "beta", "local"); err != nil || tn.HostID != "local" {
		t.Fatalf("o servidor local é aceito: %+v %v", tn, err)
	}
	for _, bad := range []string{"vps-9", "drenando"} {
		if _, err := e.createOn(t, "gama"+bad[len(bad)-1:], bad); !errors.Is(err, ErrHostInvalid) {
			t.Fatalf("%s deveria ser recusado: %v", bad, err)
		}
	}
	if list, _ := e.t.List(context.Background(), "", "gama"); len(list) != 0 {
		t.Fatalf("a recusa não pode deixar tenant criado: %+v", list)
	}
}

func TestCreateWithoutAServerUsesTheSuggestedOneOrTheLocal(t *testing.T) {
	e := newTenantEnv(t)
	e.t.Servers = fakeChooser{suggest: "vps-1", valid: map[string]bool{"vps-1": true}}
	tn, err := e.createOn(t, "acme", "")
	if err != nil || tn.HostID != "vps-1" {
		t.Fatalf("deveria usar o sugerido: %+v %v", tn, err)
	}
	e.t.Servers = fakeChooser{} // só o servidor local: nada sugerido
	tn, err = e.createOn(t, "beta", "")
	if err != nil || tn.HostID != "local" {
		t.Fatalf("sem sugestão é o local: %+v %v", tn, err)
	}
	e.t.Servers = nil // standalone e multi-tenant sem servidores remotos não mudam
	tn, err = e.createOn(t, "gama", "")
	if err != nil || tn.HostID != "local" {
		t.Fatalf("sem escolha de servidor é o local: %+v %v", tn, err)
	}
	if _, err := e.createOn(t, "delta", "vps-1"); !errors.Is(err, ErrHostInvalid) {
		t.Fatalf("sem escolha de servidor, pedir um é recusado: %v", err)
	}
}

func TestSuspendAndRemoveWaitWhileTheTenantIsBeingMoved(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")
	moving := true
	e.t.Guard = func(context.Context, string) error {
		if moving {
			return ErrTenantMoving
		}
		return nil
	}
	if err := e.t.Suspend(ctx, "ana", tn.ID, "teste"); !errors.Is(err, ErrTenantMoving) {
		t.Fatalf("Suspend = %v", err)
	}
	if err := e.t.Remove(ctx, "ana", tn.ID, "acme", "teste"); !errors.Is(err, ErrTenantMoving) {
		t.Fatalf("Remove = %v", err)
	}
	if got, _ := e.t.Get(ctx, tn.ID); got.State != StateActive || len(e.jobsOff) != 0 {
		t.Fatalf("nada pode mudar durante a movimentação: %+v", got)
	}
	moving = false
	if err := e.t.Suspend(ctx, "ana", tn.ID, "teste"); err != nil {
		t.Fatal(err)
	}
	moving = true // um tenant suspenso em movimentação também espera para ser removido
	if err := e.t.Remove(ctx, "ana", tn.ID, "acme", "teste"); !errors.Is(err, ErrTenantMoving) {
		t.Fatalf("Remove = %v", err)
	}
	moving = false
	if err := e.t.Remove(ctx, "ana", tn.ID, "acme", "teste"); err != nil {
		t.Fatal(err)
	}
}
