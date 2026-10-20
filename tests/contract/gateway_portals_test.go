package contract

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/gateway"
)

func portalSnapshot(t *testing.T, e *gwEnv) {
	t.Helper()
	err := e.store.Set(&gateway.Snapshot{Version: 2, SessionHours: 8, RevocationMinutes: 5,
		Routes: map[string]gateway.Route{
			hostProt:                {AppID: "a1", TenantID: "t1", Visibility: gateway.VisibilityProtected, Upstream: e.app.URL, Emails: []string{"ana@acme.com"}},
			hostPub:                 {AppID: "a2", TenantID: "t1", Visibility: gateway.VisibilityPublic, Upstream: e.app.URL, Suspended: true},
			"publico.apps.acme.com": {AppID: "a3", TenantID: "t2", Visibility: gateway.VisibilityPublic, Upstream: e.app.URL},
		},
		Portals: map[string]gateway.PortalRoute{
			"central.exemplo.com": {Kind: gateway.PortalCentral, Upstream: e.app.URL},
			"acme.exemplo.com":    {Kind: gateway.PortalTenant, TenantID: "t1", State: "suspended", Upstream: e.app.URL},
		}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGatewayPortalsAreForwardedWithHostIntact(t *testing.T) {
	e := newGW(t, "")
	portalSnapshot(t, e)
	for _, host := range []string{"central.exemplo.com", "acme.exemplo.com"} {
		rr := e.do(host, "/api/v1/central/me?x=1", nil)
		var got echo
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &got) != nil || got.Host != host || got.Path != "/api/v1/central/me?x=1" {
			t.Fatalf("%s = %d %s", host, rr.Code, rr.Body)
		}
		if len(got.Headers["X-Averitor-User-Email"]) != 0 {
			t.Errorf("portal não recebe identidade do gateway: %v", got.Headers)
		}
	}
}

func TestGatewayUnknownHostGetsNeutralPage(t *testing.T) {
	e := newGW(t, "")
	portalSnapshot(t, e)
	for _, host := range []string{"qualquer.exemplo.com", "removido.exemplo.com", "orcamento.exemplo.com"} {
		rr := e.do(host, "/", nil)
		if rr.Code != http.StatusNotFound || strings.Contains(rr.Body.String(), "acme") || strings.Contains(rr.Body.String(), "central") {
			t.Errorf("%s = %d %q", host, rr.Code, rr.Body)
		}
	}
}

func TestGatewaySuspendedRouteIsUnavailableEvenWhenPublic(t *testing.T) {
	e := newGW(t, "")
	portalSnapshot(t, e)
	rr := e.do(hostPub, "/", nil)
	if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "indisponível") {
		t.Fatalf("público suspenso = %d %q", rr.Code, rr.Body)
	}
	// o app de outro tenant segue no ar
	if rr := e.do("publico.apps.acme.com", "/", nil); rr.Code != 200 {
		t.Errorf("outro tenant = %d", rr.Code)
	}
}

func TestGatewayOldSnapshotWithoutPortalsStillWorks(t *testing.T) {
	e := newGW(t, "")
	raw := `{"version":1,"sessionHours":8,"revocationMinutes":5,"routes":{"` + hostPub + `":{"appId":"a2","visibility":"public","upstream":"` + e.app.URL + `"}}}`
	var snap gateway.Snapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Set(&snap); err != nil {
		t.Fatal(err)
	}
	if rr := e.do(hostPub, "/", nil); rr.Code != 200 {
		t.Errorf("standalone = %d", rr.Code)
	}
	// um gateway antigo (sem os campos novos) lê o snapshot novo sem erro
	type oldRoute struct {
		AppID, Visibility, Upstream string
	}
	var old struct {
		Routes map[string]oldRoute `json:"routes"`
	}
	b, _ := json.Marshal(gateway.Snapshot{Routes: map[string]gateway.Route{"h": {AppID: "a", TenantID: "t", Suspended: true}},
		Portals: map[string]gateway.PortalRoute{"p": {Kind: "tenant"}}})
	if err := json.Unmarshal(b, &old); err != nil || old.Routes["h"].AppID != "a" {
		t.Errorf("snapshot novo não pode quebrar quem não conhece os campos: %v", err)
	}
}
