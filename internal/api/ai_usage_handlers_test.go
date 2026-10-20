package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
)

func seedUsage(t *testing.T, e *adminEnv) string {
	t.Helper()
	s := dbtest.SeedApp(t, e.d, e.org, "orcamento")
	at := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	ins := func(status int, in, out, cost int64, errText string, user any) {
		if _, err := e.d.Write.Exec(`INSERT INTO ai_usage_events (id, at, app_id, user_id, ai_key_id, model, path, tokens_in, tokens_out, cost_micros, status, latency_ms, error)
			VALUES (?, ?, ?, ?, 'k', 'm', '/v1/chat/completions', ?, ?, ?, ?, 100, ?)`, db.NewID(), at, s.App, user, in, out, cost, status, errText); err != nil {
			t.Fatal(err)
		}
	}
	ins(200, 100, 50, 1500, "", e.userID)
	ins(200, 200, 100, 2500, "", nil)
	ins(429, 0, 0, 0, "Rate limit reached", e.userID)
	return s.App
}

func TestAIUsageReportIsAdminOnlyAndGroupsByApp(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	app := seedUsage(t, e)

	if rr := e.call("GET", "/api/v1/ai/usage", e.user, nil); rr.Code != http.StatusForbidden {
		t.Errorf("pessoa comum = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/ai/usage", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("anônimo = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/ai/usage", e.admin, nil)
	if rr.Code != 200 {
		t.Fatalf("admin = %d %s", rr.Code, rr.Body)
	}
	var out struct {
		Enabled bool
		Report  struct {
			GroupBy string
			Rows    []struct {
				Key, Label                          string
				Calls, Errors, TokensIn, CostMicros int64
			}
			Total    struct{ Calls, CostMicros int64 }
			Failures []struct {
				App, Error string
				Status     int
			}
		}
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Enabled || out.Report.GroupBy != "app" || len(out.Report.Rows) != 1 || out.Report.Rows[0].Key != app || out.Report.Rows[0].Label != "orcamento" ||
		out.Report.Rows[0].Calls != 3 || out.Report.Rows[0].Errors != 1 || out.Report.Total.CostMicros != 4000 {
		t.Errorf("relatório = %s", rr.Body)
	}
	if f := out.Report.Failures; len(f) != 1 || f[0].Status != 429 || f[0].App != "orcamento" || !strings.Contains(f[0].Error, "Rate limit") {
		t.Errorf("falhas = %+v", f)
	}
}

func TestAIUsageReportFiltersAndValidatesTheQuery(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	app := seedUsage(t, e)
	today := time.Now().UTC().Format("2006-01-02")

	get := func(q string) (int, string) {
		rr := e.call("GET", "/api/v1/ai/usage"+q, e.admin, nil)
		return rr.Code, rr.Body.String()
	}
	if code, body := get("?groupBy=user"); code != 200 || !strings.Contains(body, "(sem pessoa no editor)") || !strings.Contains(body, "maria@acme.com") {
		t.Errorf("por pessoa = %d %s", code, body)
	}
	// o dia final entra inteiro: um relatório de hoje a hoje tem os eventos de hoje
	if code, body := get("?from=" + today + "&to=" + today + "&groupBy=day"); code != 200 || !strings.Contains(body, `"calls":3`) {
		t.Errorf("hoje a hoje = %d %s", code, body)
	}
	if _, body := get("?from=2020-01-01&to=2020-01-31"); !strings.Contains(body, `"rows":[]`) || strings.Contains(body, `"rows":null`) {
		t.Errorf("período sem consumo = %s", body)
	}
	if _, body := get("?app=" + app); !strings.Contains(body, `"calls":3`) {
		t.Errorf("filtro por app = %s", body)
	}
	for _, bad := range []string{"?groupBy=banana", "?from=ontem", "?to=2026-13-40", "?from=2026-02-01&to=2026-01-01"} {
		if code, _ := get(bad); code != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, code)
		}
	}
}

func TestAIUsageExportIsACSVForAdminsOnly(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	seedUsage(t, e)
	if rr := e.call("GET", "/api/v1/ai/usage/export", e.user, nil); rr.Code != http.StatusForbidden {
		t.Errorf("pessoa comum = %d", rr.Code)
	}
	rr := e.call("GET", "/api/v1/ai/usage/export?groupBy=app", e.admin, nil)
	if rr.Code != 200 || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/csv") || !strings.Contains(rr.Header().Get("Content-Disposition"), "consumo-ia-app.csv") {
		t.Fatalf("export = %d %v", rr.Code, rr.Header())
	}
	if body := rr.Body.String(); !strings.Contains(body, "orcamento,3,1,300,150,0,0.004000") || !strings.Contains(body, "total,3,1") {
		t.Errorf("csv = %q", body)
	}
}
