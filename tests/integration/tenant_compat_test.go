package integration

import (
	"testing"

	"github.com/averitor/averitor/internal/wshosts"
)

// SC-008: um multi-tenant que só tem o servidor local e nenhum limite se comporta como antes: o ambiente liga no local, nenhuma
// recusa nova aparece e desligar e religar continuam iguais.
func TestMultiTenantWithOnlyTheLocalServerAndNoLimitsBehavesAsBefore(t *testing.T) {
	e := newHostsWSEnv(t)
	_ = e.store.MarkLost(e.ctx, e.rhost.ID, "removido") // só o servidor local resta
	e.perTenant(t, wshosts.LocalID, nil)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("abrir: %v", err)
	}
	if _, ok := e.dock.started[e.app.ID]; !ok {
		t.Fatal("o ambiente deveria ligar no servidor local")
	}
	if p := e.placement(t); p.HostID != wshosts.LocalID || !p.Running {
		t.Fatalf("colocação = %+v", p)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if p := e.placement(t); p.Running || p.HostID != wshosts.LocalID {
		t.Fatalf("depois de parar = %+v", p)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("religar: %v", err)
	}
}

// Sem o servidor por tenant (standalone), a colocação segue a regra da 005 e nenhuma tabela da 006 interfere.
func TestStandaloneKeepsPerEnvironmentPlacementAndIsNotAffectedByTheTenantTables(t *testing.T) {
	e := newHostsWSEnv(t)
	// linhas das tabelas novas para o mesmo tenant não mudam nada: sem host_id e sem limites, vale a escolha por ambiente
	if _, err := e.store.DB.Write.Exec(`INSERT INTO tenant_usage (tenant_id, disk_bytes, measured_at) VALUES (?, 1, 'x')`, e.org); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetState(e.ctx, wshosts.LocalID, wshosts.StateDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if p := e.placement(t); p.HostID != e.rhost.ID {
		t.Fatalf("a regra da 005 escolhe o servidor com folga: %+v", p)
	}
}
