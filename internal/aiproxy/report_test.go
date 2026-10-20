package aiproxy

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
)

func seedEvents(t *testing.T, d *db.DB, org string) (a1, a2, u1 string) {
	t.Helper()
	s1 := dbtest.SeedApp(t, d, org, "orcamento")
	s2 := dbtest.SeedApp(t, d, org, "estoque")
	u1 = db.NewID()
	if _, err := d.Write.Exec(`INSERT INTO users (id, org_id, email, name, role, created_at) VALUES (?, ?, 'maria@acme.com', 'Maria', 'user', 'x')`, u1, org); err != nil {
		t.Fatal(err)
	}
	day := func(n int) string { return time.Date(2026, 10, n, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano) }
	ins := func(at, app, user, key, model string, in, out, cost int64, est, status, lat int, errText string) {
		var u any
		if user != "" {
			u = user
		}
		if _, err := d.Write.Exec(`INSERT INTO ai_usage_events (id, at, app_id, user_id, ai_key_id, model, path, tokens_in, tokens_out, cost_micros, estimated, status, latency_ms, error)
			VALUES (?, ?, ?, ?, ?, ?, '/v1/chat/completions', ?, ?, ?, ?, ?, ?, ?)`, db.NewID(), at, app, u, key, model, in, out, cost, est, status, lat, errText); err != nil {
			t.Fatal(err)
		}
	}
	ins(day(1), s1.App, u1, s1.Conn, "m1", 100, 50, 1000, 0, 200, 400, "")
	ins(day(1), s1.App, u1, s1.Conn, "m1", 200, 100, 2000, 1, 200, 600, "")
	ins(day(2), s1.App, "", s1.Conn, "m1", 10, 5, 100, 0, 429, 50, "Rate limit reached")
	ins(day(2), s2.App, u1, s1.Conn, "m2", 1000, 500, 9000, 0, 200, 1000, "")
	ins(day(3), "app-apagado", "u-apagado", "k-apagada", "", 1, 1, 10, 0, 502, 5, "dial tcp: recusado")
	ins(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), s1.App, u1, s1.Conn, "m1", 999, 999, 99999, 0, 200, 1, "") // fora do período
	return s1.App, s2.App, u1
}

func TestReportGroupsByAppUserKeyModelAndDay(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	a1, _, _ := seedEvents(t, d, org)
	now := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)

	rep, err := BuildReport(ctx, d, ReportQuery{GroupBy: GroupApp}, now)
	if err != nil {
		t.Fatal(err)
	}
	// os 30 dias deixam de fora o evento de agosto; ordena por custo
	if rep.Total.Calls != 5 || rep.Total.CostMicros != 12110 || rep.Total.Errors != 2 || rep.Total.TokensIn != 1311 {
		t.Errorf("total = %+v", rep.Total)
	}
	if len(rep.Rows) != 3 || rep.Rows[0].Label != "estoque" || rep.Rows[0].CostMicros != 9000 || rep.Rows[1].Label != "orcamento" || rep.Rows[2].Label != "(app removido)" {
		t.Fatalf("por app = %+v", rep.Rows)
	}
	o := rep.Rows[1]
	if o.Key != a1 || o.Calls != 3 || o.Errors != 1 || o.Estimated != 1 || o.TokensIn != 310 || o.TokensOut != 155 || o.AvgLatencyMs != 350 {
		t.Errorf("linha do orçamento = %+v", o)
	}

	byUser, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupUser}, now)
	labels := map[string]int64{}
	for _, r := range byUser.Rows {
		labels[r.Label] = r.Calls
	}
	if labels["Maria"] != 3 || labels["(sem pessoa no editor)"] != 1 || labels["(pessoa removida)"] != 1 {
		t.Errorf("por pessoa = %v", labels)
	}
	byKey, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupKey}, now)
	if len(byKey.Rows) != 2 || byKey.Rows[0].CostMicros != 12100 {
		t.Errorf("por chave = %+v", byKey.Rows)
	}
	byModel, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupModel}, now)
	if len(byModel.Rows) != 3 {
		t.Errorf("por modelo = %+v", byModel.Rows)
	}
	byDay, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupDay}, now)
	if len(byDay.Rows) != 3 || byDay.Rows[0].Key != "2026-10-03" || byDay.Rows[2].Calls != 2 {
		t.Errorf("por dia = %+v", byDay.Rows)
	}

	// filtros: um app e um período
	one, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupApp, AppID: a1}, now)
	if one.Total.Calls != 3 || len(one.Rows) != 1 {
		t.Errorf("filtro por app = %+v", one.Total)
	}
	win, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupApp, From: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)}, now)
	if win.Total.Calls != 2 {
		t.Errorf("filtro por período = %+v", win.Total)
	}
	all, _ := BuildReport(ctx, d, ReportQuery{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, now)
	if all.Total.Calls != 6 || all.GroupBy != GroupApp {
		t.Errorf("período largo = %+v %s", all.Total, all.GroupBy)
	}

	// as falhas vêm da mais recente para a mais antiga, com o motivo
	if len(rep.Failures) != 2 || rep.Failures[0].Status != 502 || rep.Failures[0].App != "(app removido)" || rep.Failures[1].Status != 429 ||
		rep.Failures[1].App != "orcamento" || !strings.Contains(rep.Failures[1].Error, "Rate limit") {
		t.Errorf("falhas = %+v", rep.Failures)
	}
	empty, err := BuildReport(ctx, dbtest.Open(t), ReportQuery{}, now)
	if err != nil || empty.Total.Calls != 0 || len(empty.Rows) != 0 || empty.Rows == nil || empty.Failures == nil {
		t.Errorf("relatório vazio = %+v %v", empty, err)
	}
}

func TestReportCSVIsSafeForSpreadsheets(t *testing.T) {
	rep := &Report{GroupBy: GroupUser, Rows: []ReportRow{{Label: "=HYPERLINK(\"http://x\")", Calls: 2, CostMicros: 1500000}, {Label: "Maria, a \"boa\"", Calls: 1}}, Total: ReportRow{Label: "total", Calls: 3}}
	var buf bytes.Buffer
	if err := rep.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "\ufeff") || strings.Contains(out, "\n=HYPERLINK") || !strings.Contains(out, "'=HYPERLINK") {
		t.Errorf("fórmula não neutralizada: %q", out)
	}
	if !strings.Contains(out, "1.500000") || !strings.Contains(out, `"Maria, a ""boa"""`) {
		t.Errorf("csv = %q", out)
	}
}
