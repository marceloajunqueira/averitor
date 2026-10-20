package appaccess_test

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/gateway"
)

func TestSnapshotAllMarksTenantsAndSuspension(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.Upstream = func(context.Context, string, *apps.App) string { return "http://app:3000" }
	portals := map[string]gateway.PortalRoute{"acme.exemplo.com": {Kind: gateway.PortalTenant, TenantID: e.org, Upstream: "http://averitor:8080"}}

	snap, tag, err := e.svc.SnapshotAll(ctx, []appaccess.TenantRoute{{ID: e.org}, {ID: "sem-apps"}}, portals)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := snap.Routes["orcamento.apps.acme.com"]
	if !ok || r.TenantID != e.org || r.Suspended || r.Visibility != apps.VisibilityProtected || len(r.Emails) == 0 {
		t.Fatalf("rota = %+v ok=%v", r, ok)
	}
	if _, ok := snap.Portals["acme.exemplo.com"]; !ok {
		t.Error("o portal do tenant deve ir no snapshot")
	}
	v1 := snap.Version

	// nada mudou: mesmo ETag e mesma versão
	if snap2, tag2, _ := e.svc.SnapshotAll(ctx, []appaccess.TenantRoute{{ID: e.org}, {ID: "sem-apps"}}, portals); tag2 != tag || snap2.Version != v1 {
		t.Errorf("sem mudança a versão não sobe: %d -> %d", v1, snap2.Version)
	}

	// suspender o tenant muda o snapshot e sobe a versão
	snap3, tag3, err := e.svc.SnapshotAll(ctx, []appaccess.TenantRoute{{ID: e.org, Suspended: true}, {ID: "sem-apps"}}, portals)
	if err != nil || tag3 == tag || snap3.Version <= v1 || !snap3.Routes["orcamento.apps.acme.com"].Suspended {
		t.Fatalf("suspenso: tag igual=%v versão=%d rota=%+v err=%v", tag3 == tag, snap3.Version, snap3.Routes["orcamento.apps.acme.com"], err)
	}
}
