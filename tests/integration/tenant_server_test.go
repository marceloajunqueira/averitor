package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/workspaces"
	"github.com/averitor/averitor/internal/wshosts"
)

// perTenant liga o servidor por tenant (multi-tenant) ao ambiente de teste: o tenant do app usa o servidor indicado.
func (e *hostsWSEnv) perTenant(t *testing.T, hostID string, alert func(kind string)) {
	t.Helper()
	placer := &wshosts.Placer{
		Store: e.store, PerTenant: true,
		Runtime: func(id string) (wshosts.HostRuntime, error) { return e.router.RuntimeOfHost(e.ctx, id) },
		Alert: func(_ context.Context, kind, _, _ string, _ map[string]any) {
			if alert != nil {
				alert(kind)
			}
		},
	}
	e.svc.Placer = wshosts.ServiceAdapter{P: placer}
	if _, err := e.store.DB.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at, host_id) VALUES (?, 'acme', 'Acme', 'active', 't', ?)`, e.org, hostID); err != nil {
		t.Fatal(err)
	}
}

func TestTenantEnvironmentsLiveOnlyOnTheTenantsServerEvenWhenAnotherHasMoreRoom(t *testing.T) {
	e := newHostsWSEnv(t)
	e.perTenant(t, e.rhost.ID, nil)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.remote.f.started[e.app.ID]; !ok || len(e.dock.started) != 0 {
		t.Fatalf("o ambiente deveria ligar só no servidor do tenant (remoto=%v, local=%d)", ok, len(e.dock.started))
	}
	if p := e.placement(t); p.HostID != e.rhost.ID {
		t.Fatalf("colocação = %+v", p)
	}
}

func TestTenantServerWithoutRoomRefusesWithoutUsingAnotherServerAndAlertsTheSuperAdmin(t *testing.T) {
	e := newHostsWSEnv(t)
	var alerts []string
	e.perTenant(t, e.rhost.ID, func(kind string) { alerts = append(alerts, kind) })
	if err := e.store.SetState(e.ctx, e.rhost.ID, wshosts.StateDisabled); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if !errors.Is(err, workspaces.ErrCapacityFull) {
		t.Fatalf("sem capacidade no servidor do tenant a pessoa vê o limite de sempre: %v", err)
	}
	if len(e.dock.started) != 0 {
		t.Fatal("o ambiente não pode ir para outro servidor, mesmo com o local livre")
	}
	if ws := e.state(t); ws.State != "stopped" {
		t.Fatalf("o ambiente continua desligado, está %q", ws.State)
	}
	if len(alerts) == 0 || alerts[len(alerts)-1] != "host_no_capacity" {
		t.Fatalf("o super admin deveria ser alertado: %v", alerts)
	}
}

func TestTenantBeingMovedCannotStartEnvironments(t *testing.T) {
	e := newHostsWSEnv(t)
	e.perTenant(t, e.rhost.ID, nil)
	if _, err := e.store.DB.Write.Exec(`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, queued_at) VALUES ('m1', ?, ?, 'local', 'queued', 't')`, e.org, e.rhost.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err == nil {
		t.Fatal("em manutenção o ambiente não liga")
	}
	if len(e.dock.started) != 0 || len(e.remote.f.started) != 0 {
		t.Fatal("nada deveria ter ligado")
	}
	if ws := e.state(t); ws.State != "stopped" {
		t.Fatalf("o ambiente só continua desligado, sem erro técnico: %q", ws.State)
	}
}
