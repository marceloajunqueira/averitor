package aiproxy

import (
	"bytes"
	"context"
	"encoding/csv"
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

func TestReportByMinuteListsTheHeaviestMinutesAndFailuresCarryTheLimitDetails(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := dbtest.SeedApp(t, d, org, "orcamento")
	ins := func(at string, in, out int64, status int, conc int, limits string) {
		if _, err := d.Write.Exec(`INSERT INTO ai_usage_events (id, at, app_id, ai_key_id, model, path, tokens_in, tokens_out, status, concurrent, limits, max_tokens, request_bytes, messages, tools, error)
			VALUES (?, ?, ?, 'k', 'm', '/v1/chat/completions', ?, ?, ?, ?, ?, 4096, 90000, 12, 3, ?)`,
			db.NewID(), at, s.App, in, out, status, conc, limits, map[bool]string{true: "Rate limit", false: ""}[status == 429]); err != nil {
			t.Fatal(err)
		}
	}
	ins("2026-10-10T10:00:05Z", 40000, 1000, 200, 1, "")
	ins("2026-10-10T10:00:40Z", 50000, 2000, 200, 3, "")
	ins("2026-10-10T10:00:55Z", 60000, 0, 429, 4, "retry-after=11; x-ratelimit-remaining-tokens=0")
	ins("2026-10-10T10:05:00Z", 100, 10, 200, 1, "")
	ins("2026-10-10T11:30:00Z", 500, 50, 200, 2, "")
	now := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)

	rep, err := BuildReport(ctx, d, ReportQuery{GroupBy: GroupMinute}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 3 || rep.Rows[0].Key != "2026-10-10T10:00" || rep.Rows[0].TokensIn != 150000 || rep.Rows[0].Calls != 3 || rep.Rows[0].PeakConcurrent != 4 || rep.Rows[0].Errors != 1 {
		t.Fatalf("minutos mais pesados = %+v", rep.Rows)
	}
	if rep.Rows[1].Key != "2026-10-10T11:30" || rep.Rows[2].Key != "2026-10-10T10:05" {
		t.Errorf("ordem = %+v", rep.Rows)
	}
	if rep.Total.PeakConcurrent != 4 {
		t.Errorf("pico total = %d", rep.Total.PeakConcurrent)
	}
	f := rep.Failures
	if len(f) != 1 || f[0].MaxTokens != 4096 || f[0].RequestBytes != 90000 || f[0].Messages != 12 || f[0].Tools != 3 || f[0].Concurrent != 4 ||
		!strings.Contains(f[0].Limits, "retry-after=11") {
		t.Errorf("detalhes da falha = %+v", f)
	}
	// só os 100 minutos mais pesados
	for i := 0; i < 130; i++ {
		ins(time.Date(2026, 10, 9, 0, i, 0, 0, time.UTC).Format(time.RFC3339), 1, 1, 200, 1, "")
	}
	big, _ := BuildReport(ctx, d, ReportQuery{GroupBy: GroupMinute}, now)
	if len(big.Rows) != 100 {
		t.Errorf("linhas por minuto = %d, esperado no máximo 100", len(big.Rows))
	}
}

func TestReportCSVHeaderAndRowsHaveTheSameColumns(t *testing.T) {
	rep := &Report{GroupBy: GroupApp, Rows: []ReportRow{{Label: "a", Calls: 1, PeakConcurrent: 5}}, Total: ReportRow{Label: "total"}}
	var buf bytes.Buffer
	if err := rep.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(buf.String(), "\ufeff")))
	recs, err := r.ReadAll() // falha se alguma linha tiver número de colunas diferente do cabeçalho
	if err != nil || len(recs) != 3 {
		t.Fatalf("csv inconsistente: %v %v", recs, err)
	}
	if recs[0][len(recs[0])-1] != "pico_simultaneas" || recs[1][len(recs[1])-1] != "5" {
		t.Errorf("última coluna = %q / %q", recs[0], recs[1])
	}
}

func TestReportByKeyAndMinuteSeparatesEachKeysPeak(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := dbtest.SeedApp(t, d, org, "orcamento") // cria a chave de IA do tipo conexão; a de IA vem abaixo
	for _, k := range [][2]string{{"kA", "Fireworks financeiro"}, {"kB", "Fireworks vendas"}} {
		if _, err := d.Write.Exec(`INSERT INTO ai_keys (id, org_id, name, base_url, model, api_key_enc, created_at) VALUES (?, ?, ?, 'https://x', 'm', x'00', 'x')`, k[0], org, k[1]); err != nil {
			t.Fatal(err)
		}
	}
	ins := func(at, key string, in int64) {
		if _, err := d.Write.Exec(`INSERT INTO ai_usage_events (id, at, app_id, ai_key_id, model, path, tokens_in, tokens_out, status) VALUES (?, ?, ?, ?, 'm', '/v1/chat/completions', ?, 0, 200)`,
			db.NewID(), at, s.App, key, in); err != nil {
			t.Fatal(err)
		}
	}
	ins("2026-10-10T10:00:10Z", "kA", 200000)
	ins("2026-10-10T10:00:50Z", "kA", 150000) // kA passou de 300 mil no minuto
	ins("2026-10-10T10:00:30Z", "kB", 90000)  // kB, no mesmo minuto, ficou longe
	ins("2026-10-10T10:01:00Z", "kB", 120000)
	rep, err := BuildReport(ctx, d, ReportQuery{GroupBy: GroupKeyMinute}, time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 3 || rep.Rows[0].Label != "Fireworks financeiro · 2026-10-10T10:00" || rep.Rows[0].TokensIn != 350000 ||
		rep.Rows[1].Label != "Fireworks vendas · 2026-10-10T10:01" || rep.Rows[2].Label != "Fireworks vendas · 2026-10-10T10:00" || rep.Rows[2].TokensIn != 90000 {
		t.Errorf("chave · minuto = %+v", rep.Rows)
	}
}
