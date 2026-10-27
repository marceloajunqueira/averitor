package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/tenantlimits"
)

// As rotas de quem usa o produto num tenant (admin e user) nunca devolvem nome, id, endereço, versão ou capacidade de servidor:
// o servidor é um assunto da central (spec 006, SC-006). A operação do multi-tenant traz a cota no lugar do card do servidor.
func TestTenantFacingRoutesNeverExposeTheServer(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	e.ops.Quota = func(context.Context, string) (*tenantlimits.View, bool) { return &tenantlimits.View{}, true }
	ctx := context.Background()
	for _, k := range []string{alerts.KindCapacityFull, alerts.KindDiskLimit} {
		if err := e.alerts.Create(ctx, alerts.Alert{OrgID: e.org, Kind: k, Severity: alerts.SeverityHigh, MessageKey: "alert." + k}); err != nil {
			t.Fatal(err)
		}
	}
	forbidden := []string{`"server"`, "hostId", "hostName", "hostTotal", "hostUsed", "hostCpu", "hostDisk", "agentVersion", "workspace_hosts", "dockerVersion", "https://host", "vps-"}
	routes := []string{"/api/v1/operations", "/api/v1/operations/history", "/api/v1/queue", "/api/v1/alerts", "/api/v1/apps", "/api/v1/audit", "/api/v1/my/apps", "/api/v1/me"}
	for _, who := range []struct {
		name   string
		cookie *http.Cookie
	}{{"admin", e.admin}, {"user", e.user}} {
		for _, path := range routes {
			rr := e.call("GET", path, who.cookie, nil)
			if rr.Code == http.StatusNotFound {
				continue // rota que este ambiente de teste não monta
			}
			body := rr.Body.String()
			for _, f := range forbidden {
				if strings.Contains(body, f) {
					t.Fatalf("%s %s expõe %q: %s", who.name, path, f, body)
				}
			}
		}
	}
}
