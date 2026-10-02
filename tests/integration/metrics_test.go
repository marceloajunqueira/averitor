package integration

import (
	"context"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/alerts"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/metrics"
	"github.com/craftero/craftero/internal/scheduler"
)

func TestCollectorSamplesOncePerMinuteComputesCPUAndPrunes(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	var cpuNanos uint64
	now := time.Date(2026, 1, 10, 9, 0, 5, 0, time.UTC)
	col := &metrics.Collector{
		DB: e.d, Apps: e.apps, Settings: e.set,
		Stats: func(context.Context, string) (*metrics.Stats, error) {
			return &metrics.Stats{MemBytes: 200 << 20, CPUNanos: cpuNanos}, nil
		},
		ReadServer: func() (uint64, uint64, error) { return 80 << 20, cpuNanos / 2, nil },
		Now:        func() time.Time { return now },
	}
	count := func(where string) int {
		var n int
		_ = e.d.Read.QueryRow(`SELECT COUNT(1) FROM metrics_samples WHERE ` + where).Scan(&n)
		return n
	}

	if err := col.Collect(e.ctx); err != nil { // 09:00:05
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second) // 09:00:35: mesmo minuto, sem nova amostra
	cpuNanos += 15_000_000_000      // 15 s de CPU em 30 s = 500 millicores
	_ = col.Collect(e.ctx)
	if count("scope='workspace' AND mem_bytes > 0") != 1 || count("scope='server'") != 1 {
		t.Fatal("no máximo uma amostra por minuto por escopo")
	}
	now = now.Add(30 * time.Second) // 09:01:05: novo minuto
	cpuNanos += 15_000_000_000
	_ = col.Collect(e.ctx)
	if count("scope='workspace' AND mem_bytes > 0") != 2 {
		t.Fatal("o novo minuto deve gerar amostra")
	}
	list, err := metrics.History(e.ctx, e.d, e.org, "workspace", e.ws.ID, "", "")
	if err != nil || len(list) != 2 || list[0].TS >= list[1].TS || list[1].CPUMillis != 500 || list[1].MemBytes != 200<<20 {
		t.Fatalf("histórico = %+v %v", list, err)
	}

	// só ambientes ligados são medidos
	_ = e.apps.SetWorkspaceRuntime(e.ctx, e.ws.ID, apps.StateStopped, "", "")
	now = now.Add(time.Minute)
	_ = col.Collect(e.ctx)
	if count("scope='workspace' AND mem_bytes > 0") != 2 {
		t.Fatal("ambiente em pausa não é medido")
	}

	// retenção: amostras com mais de 7 dias são apagadas
	_, _ = e.d.Write.Exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes) VALUES (?, 'workspace', ?, 1)`, now.AddDate(0, 0, -8).Format(time.RFC3339Nano), e.ws.ID)
	now = now.Add(2 * time.Hour)
	if err := col.Collect(e.ctx); err != nil {
		t.Fatal(err)
	}
	if count("mem_bytes = 1") != 0 {
		t.Fatal("amostra fora da retenção deveria ter sido apagada")
	}
	if count("scope='workspace' AND mem_bytes > 1") != 2 {
		t.Fatal("as amostras dentro da retenção devem permanecer")
	}
}

func TestAIKeyProbeRaisesAlertOnlyForRejectedKey(t *testing.T) {
	e := newWSEnv(t)
	var result error
	probe := &scheduler.AIKeyProbe{
		Keys: e.ai, Alerts: e.al,
		Validate: func(context.Context, aikeys.AI, string) error { return result },
	}
	// rede fora do ar: sem alerta
	result = aikeys.ErrUnreachable
	if err := probe.Run(e.ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.al.UnreadCount(e.ctx, e.org); n != 0 {
		t.Fatalf("falha de rede não gera alerta: %d", n)
	}
	// chave boa: sem alerta
	result = nil
	_ = probe.Run(e.ctx)
	if n, _ := e.al.UnreadCount(e.ctx, e.org); n != 0 {
		t.Fatal("chave válida não gera alerta")
	}
	// chave recusada: alerta de gravidade alta, sem repetir enquanto não lido
	result = aikeys.ErrKeyRejected
	_ = probe.Run(e.ctx)
	_ = probe.Run(e.ctx)
	list, _ := e.al.List(e.ctx, e.org, true, 10)
	if len(list) != 1 || list[0].Kind != alerts.KindAIKeyInvalid || list[0].Severity != alerts.SeverityHigh {
		t.Fatalf("alertas = %+v", list)
	}
}
