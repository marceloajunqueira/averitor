package integration

import (
	"errors"
	"net/http"
	"testing"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/workspaces"
)

func (e *hostsWSEnv) limit(t *testing.T, l tenantlimits.Limits) {
	t.Helper()
	if err := (&tenantlimits.Store{DB: e.store.DB}).Put(e.ctx, e.org, l, "ana"); err != nil {
		t.Fatal(err)
	}
}

func int64p(n int64) *int64 { return &n }

func asLimit(t *testing.T, err error) (*tenantlimits.LimitError, *apierr.Error) {
	t.Helper()
	var le *tenantlimits.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("esperava recusa por cota: %v", err)
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) {
		t.Fatal("a recusa precisa chegar à API com código")
	}
	return le, coded.APIError()
}

func TestOpeningAnEnvironmentOverTheTenantQuotaIsRefusedAndLeavesItStopped(t *testing.T) {
	e := newHostsWSEnv(t)
	e.limit(t, tenantlimits.Limits{MemoryMB: int64p(100)}) // menor que um único ambiente (512 MB)
	_, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	le, api := asLimit(t, err)
	if le.Limit != "memory" || le.Needs <= le.Max {
		t.Fatalf("a recusa deveria dizer que o limite é menor que um ambiente: %+v", le)
	}
	if api.Status != http.StatusConflict || api.Code != "tenant.limit.memory" || api.Params["needs"] == nil {
		t.Fatalf("erro de API = %+v", api)
	}
	if len(e.dock.started) != 0 || len(e.remote.f.started) != 0 {
		t.Fatal("nada deveria ter ligado")
	}
	if ws := e.state(t); ws.State != "stopped" {
		t.Fatalf("o ambiente só continua desligado, está %q", ws.State)
	}
	if _, err := e.store.PlacementOf(e.ctx, e.app.ID); err == nil {
		t.Fatal("a recusa por cota não grava colocação")
	}
	if errors.Is(err, workspaces.ErrCapacityFull) {
		t.Fatal("não é falta de capacidade do servidor")
	}
}

func TestRunningLimitCountsLiveEnvironmentsAndFreesUpWhenStopped(t *testing.T) {
	e := newHostsWSEnv(t)
	e.limit(t, tenantlimits.Limits{MaxRunning: int64p(1)})
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("o primeiro cabe: %v", err)
	}
	// o mesmo ambiente de novo não gasta outra vaga
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("reabrir o mesmo ambiente: %v", err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	e.limit(t, tenantlimits.Limits{MaxRunning: int64p(1), MemoryMB: int64p(100)})
	asLimit(t, func() error { _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); return err }())
}
