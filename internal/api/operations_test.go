package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/tenantlimits"
)

func TestAlertsEndpointsAndUnreadCounter(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	ctx := context.Background()
	for _, k := range []string{alerts.KindAIKeyInvalid, alerts.KindCapacityFull} {
		if err := e.alerts.Create(ctx, alerts.Alert{OrgID: e.org, Kind: k, Severity: alerts.SeverityHigh, MessageKey: "alert." + k}); err != nil {
			t.Fatal(err)
		}
	}
	if rr := e.call("GET", "/api/v1/alerts", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user vendo alertas = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/alerts", e.admin, nil)
	var body struct {
		Alerts []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"alerts"`
		Unread int `json:"unread"`
	}
	body = decodeJSON[struct {
		Alerts []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"alerts"`
		Unread int `json:"unread"`
	}](t, rr)
	if len(body.Alerts) != 2 || body.Unread != 2 {
		t.Fatalf("alertas = %+v", body)
	}
	if rr := e.call("POST", "/api/v1/alerts/"+body.Alerts[0].ID+"/read", e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("marcar lido = %d %s", rr.Code, rr.Body)
	}
	after := e.call("GET", "/api/v1/alerts?unread=1", e.admin, nil)
	if !strings.Contains(after.Body.String(), `"unread":1`) {
		t.Fatalf("contador = %s", after.Body)
	}
}

func TestOperationsShowsStateOwnerTTLAndUsage(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	ctx := context.Background()
	area, _ := e.areas.Create(ctx, e.org, "Financeiro")
	repo := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))
	rec := decodeJSON[recipeJSON](t, e.call("POST", "/api/v1/recipes", e.admin, map[string]any{
		"name": "Web", "areaIds": []string{area.ID}, "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "initialFiles": testInitialFiles, "resources": map[string]any{"diskMB": 300},
	}))
	v, _ := e.rec.LatestVersion(ctx, rec.ID)
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: rec.ID, RecipeVersionID: v.ID, Name: "orcamento"}
	_ = e.apps.Create(ctx, app)
	ws := &apps.Workspace{OrgID: e.org, AppID: app.ID, DataPath: "/x", State: apps.StateRunning}
	_ = e.apps.CreateWorkspace(ctx, ws)
	ttl := time.Now().UTC().Add(-time.Hour)
	_ = e.apps.SetTTLStart(ctx, ws.ID, ttl.Format(time.RFC3339Nano))
	for _, q := range []struct {
		scope, wid     string
		mem, cpu, disk int64
	}{
		{"workspace", ws.ID, 300 << 20, 250, 0},
		{"workspace", ws.ID, 0, 0, 120 << 20},
		{"server", "", 90 << 20, 40, 0},
	} {
		var wid any
		if q.wid != "" {
			wid = q.wid
		}
		if _, err := e.d.Write.Exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES (?,?,?,?,?,?)`,
			db.Now(), q.scope, wid, q.mem, q.cpu, q.disk); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.lock.Acquire(ctx, ws.ID, e.userID)

	rr := e.call("GET", "/api/v1/operations", e.admin, nil)
	out := decodeJSON[operationsResponse](t, rr)
	if out.Running != 1 || out.Max != 20 || len(out.Workspaces) != 1 || out.Server.MemBytes != 90<<20 {
		t.Fatalf("operações = %s", rr.Body)
	}
	// a memória do servidor é a da máquina (total e em uso), e não só a do processo do Averitor
	if out.Server.HostTotalBytes != 22<<30 || out.Server.HostUsedBytes != 16<<30 {
		t.Fatalf("memória do servidor = %+v", out.Server)
	}
	if out.Server.HostCPUPercent != 37.5 || out.Server.HostCPUs != 8 {
		t.Fatalf("CPU do servidor = %+v", out.Server)
	}
	if out.Server.HostDiskTotalBytes != 500<<30 || out.Server.HostDiskUsedBytes != 180<<30 {
		t.Fatalf("disco do servidor = %+v", out.Server)
	}
	w0 := out.Workspaces[0]
	if w0.AppName != "orcamento" || w0.AreaName != "Financeiro" || w0.State != "running" || w0.MemBytes != 300<<20 || w0.CPUMillis != 250 ||
		w0.DiskBytes != 120<<20 || w0.DiskMeasuredAt == "" || w0.DiskLimitBytes != 300<<20 || w0.CPULimitMillis != 1000 || w0.MemLimitBytes != 2048<<20 || w0.TTLStartedAt == "" || w0.TTLEndsAt == "" {
		t.Fatalf("workspace = %+v", w0)
	}

	// parado, o ambiente não mostra a memória da última vez que rodou; o disco continua
	if err := e.apps.SetWorkspaceRuntime(ctx, ws.ID, apps.StateStopped, "", ""); err != nil {
		t.Fatal(err)
	}
	stopped := decodeJSON[operationsResponse](t, e.call("GET", "/api/v1/operations", e.admin, nil)).Workspaces[0]
	if stopped.MemBytes != 0 || stopped.CPUMillis != 0 || stopped.DiskBytes != 120<<20 {
		t.Fatalf("ambiente parado = %+v", stopped)
	}

	hist := e.call("GET", "/api/v1/operations/history?scope=workspace&workspaceId="+ws.ID, e.admin, nil)
	if hist.Code != 200 || strings.Count(hist.Body.String(), `"scope":"workspace"`) != 2 {
		t.Fatalf("histórico = %d %s", hist.Code, hist.Body)
	}
	if bad := e.call("GET", "/api/v1/operations/history?from=ontem", e.admin, nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("from inválido = %d", bad.Code)
	}
	if bad := e.call("GET", "/api/v1/operations/history?scope=xyz", e.admin, nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("scope inválido = %d", bad.Code)
	}
}

func TestAuditEndpointFiltersAndIsAdminOnly(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	// criar uma conexão e uma Receita gera trilha de auditoria
	e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"})
	if rr := e.call("GET", "/api/v1/audit", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user vendo auditoria = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/audit?action=connection.", e.admin, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"action":"connection.create"`) || !strings.Contains(rr.Body.String(), "admin@acme.com") {
		t.Fatalf("auditoria = %d %s", rr.Code, rr.Body)
	}
	if none := e.call("GET", "/api/v1/audit?action=recipe.", e.admin, nil); strings.Contains(none.Body.String(), "connection") {
		t.Fatalf("filtro por ação: %s", none.Body)
	}
	if bad := e.call("GET", "/api/v1/audit?from=ontem", e.admin, nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("from inválido = %d", bad.Code)
	}
}

func TestOperationsInMultiTenantShowsTheQuotaAndNeverTheServer(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	max := int64(3)
	view := &tenantlimits.View{HasLimits: true, Limits: tenantlimits.Limits{MaxRunning: &max}, Running: tenantlimits.Item{Used: 2, Limit: &max, Band: 0}}
	e.ops.Quota = func(_ context.Context, tenantID string) (*tenantlimits.View, bool) {
		if tenantID != e.org {
			t.Errorf("a cota é do tenant da requisição: %s", tenantID)
		}
		return view, true
	}
	rr := e.call("GET", "/api/v1/operations", e.admin, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("operações = %d %s", rr.Code, rr.Body)
	}
	body := rr.Body.String()
	for _, leak := range []string{`"server"`, "hostTotalBytes", "hostCpu", "hostDisk", "memBytes\":90"} {
		if strings.Contains(body, leak) {
			t.Fatalf("o multi-tenant não pode trazer dados do servidor (%s): %s", leak, body)
		}
	}
	type quotaBody struct {
		Quota *struct {
			HasLimits bool `json:"hasLimits"`
			Usage     struct {
				Running struct {
					Used  int64  `json:"used"`
					Limit *int64 `json:"limit"`
				} `json:"running"`
			} `json:"usage"`
		} `json:"quota"`
	}
	out := decodeJSON[quotaBody](t, rr)
	if out.Quota == nil || !out.Quota.HasLimits || out.Quota.Usage.Running.Used != 2 || *out.Quota.Usage.Running.Limit != 3 {
		t.Fatalf("quota = %s", body)
	}

	// sem limite definido: hasLimits=false e o consumo continua
	e.ops.Quota = func(context.Context, string) (*tenantlimits.View, bool) { return &tenantlimits.View{}, true }
	if rr := e.call("GET", "/api/v1/operations", e.admin, nil); !strings.Contains(rr.Body.String(), `"hasLimits":false`) || strings.Contains(rr.Body.String(), `"server"`) {
		t.Fatalf("sem limites = %s", rr.Body)
	}
}

func TestOperationsStandaloneKeepsTheServerCardAndHasNoQuota(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	rr := e.call("GET", "/api/v1/operations", e.admin, nil)
	body := rr.Body.String()
	for _, want := range []string{`"server":{`, `"hostTotalBytes":`, `"hostCpus":8`, `"running":0`, `"workspaces":[`} {
		if !strings.Contains(body, want) {
			t.Fatalf("a resposta do standalone mudou: falta %s em %s", want, body)
		}
	}
	if strings.Contains(body, `"quota"`) {
		t.Fatalf("o standalone não tem cota: %s", body)
	}
}
