package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/scan"
)

const secretFile = `import os
KEY = """-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgOEePzNm0tRgeLezV6ffAt0gun
VTLw7onLRnrq0/IzW7yWR7QkrmBL7jTKEn5u+qKhbwKfBstIs+bMY2Zkp18gnTxK
LxoS2tFczGkPLPgizskuemMghRniWaoLcyehkd3qqGElvW/VDL5AaWTg0nLVkjRo
-----END RSA PRIVATE KEY-----"""
`

func newScanEnv(t *testing.T, runner scan.Runner) (*provEnv, *scan.Service, string, string) {
	t.Helper()
	e := newProvEnv(t)
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "tmp", "scan")
	svc := &scan.Service{
		DB: e.engine.DB, Apps: e.appsR, Areas: e.engine.Areas, Recipes: e.engine.Recipes, Repos: fakeProviders{e.repo, e.pub},
		Alerts: e.alerts, Runner: runner, TmpDir: tmp,
	}
	return e, svc, res.App.ID, tmp
}

func TestScanFindsSecretRaisesHighAlertWithoutValueAndCleanAppShowsNoAlerts(t *testing.T) {
	e, svc, appID, tmp := newScanEnv(t, scan.ScanDir)

	// app limpo: "Sem alertas", com a data da análise
	e.repo.snapshot = map[string]string{"app.py": "print('oi')\n"}
	svc.Now = func() time.Time { return time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC) }
	if err := svc.Scan(e.ctx, e.org, appID, scan.TriggerPush); err != nil {
		t.Fatal(err)
	}
	sums, _ := svc.Summaries(e.ctx, e.org)
	if len(sums) != 1 || sums[0].Status != scan.StatusClean || sums[0].Count != 0 || !strings.HasPrefix(sums[0].ScannedAt, "2026-01-10T09:00:00") {
		t.Fatalf("resumo limpo = %+v", sums)
	}
	if n, _ := e.alerts.UnreadCount(e.ctx, e.org); n != 0 {
		t.Fatalf("app limpo não gera alerta: %d", n)
	}
	if n, a, err := svc.OpenCount(e.ctx, e.org); err != nil || n != 0 || a != 0 {
		t.Fatalf("app limpo: achados em aberto = %d em %d apps (%v)", n, a, err)
	}

	// commit com segredo: achado, alerta de gravidade alta, sem o valor
	e.repo.snapshot = map[string]string{"app.py": secretFile, "README.md": "oi\n"}
	svc.Now = func() time.Time { return time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC) }
	if err := svc.Scan(e.ctx, e.org, appID, scan.TriggerPush); err != nil {
		t.Fatal(err)
	}
	sums, _ = svc.Summaries(e.ctx, e.org)
	if sums[0].Status != scan.StatusFindings || sums[0].Count != 1 || sums[0].Findings[0].File != "app.py" || sums[0].Findings[0].RuleID != "private-key" || sums[0].Findings[0].Line == 0 {
		t.Fatalf("resumo com achado = %+v", sums[0])
	}
	list, _ := e.alerts.List(e.ctx, e.org, true, 10)
	if n, a, err := svc.OpenCount(e.ctx, e.org); err != nil || n != 1 || a != 1 {
		t.Fatalf("com achado: achados em aberto = %d em %d apps (%v)", n, a, err)
	}
	if len(list) != 1 || list[0].Kind != alerts.KindSecretExposed || list[0].Severity != alerts.SeverityHigh || list[0].AppID != appID {
		t.Fatalf("alertas = %+v", list)
	}
	dump := list[0].MessageKey + " " + strings.Join(func() []string {
		var out []string
		for k, v := range list[0].Params {
			out = append(out, k+"="+toString(v))
		}
		return out
	}(), " ")
	if strings.Contains(dump, "MIIEow") || strings.Contains(dump, "BEGIN RSA") {
		t.Fatalf("o valor do segredo vazou no alerta: %s", dump)
	}
	var stored string
	_ = e.engine.DB.Read.QueryRow(`SELECT group_concat(rule_id || file, ',') FROM scan_findings`).Scan(&stored)
	if strings.Contains(stored, "MIIEow") {
		t.Fatal("o segredo não pode ser gravado")
	}

	// depois da análise, o conteúdo do repositório não fica no disco
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("diretório temporário não foi limpo: %v", entries)
	}

	// corrigido: volta a "Sem alertas" na última análise
	e.repo.snapshot = map[string]string{"app.py": "print('ok')\n"}
	svc.Now = func() time.Time { return time.Date(2026, 1, 10, 11, 0, 0, 0, time.UTC) }
	_ = svc.Scan(e.ctx, e.org, appID, scan.TriggerDaily)
	if sums, _ = svc.Summaries(e.ctx, e.org); sums[0].Status != scan.StatusClean {
		t.Fatalf("depois de corrigir: %+v", sums[0])
	}
	if n, _, _ := svc.OpenCount(e.ctx, e.org); n != 0 {
		t.Fatalf("corrigido: ainda há %d achados em aberto", n)
	}
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, i := range x {
			parts = append(parts, toString(i))
		}
		return strings.Join(parts, ",")
	default:
		return "n"
	}
}

func TestScanQueueRunsOneRepositoryAtATimeAndDailyCoversStaleApps(t *testing.T) {
	var running, maxRunning, runs atomic.Int32
	runner := func(ctx context.Context, dir string) ([]scan.Finding, error) {
		c := running.Add(1)
		for {
			m := maxRunning.Load()
			if c <= m || maxRunning.CompareAndSwap(m, c) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		runs.Add(1)
		return nil, nil
	}
	e, svc, appID, _ := newScanEnv(t, runner)
	other, err := e.create(t, "outro-app")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, other.RunID); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { svc.Run(ctx, nil); close(done) }()
	svc.Enqueue(e.org, appID, scan.TriggerPush)
	svc.Enqueue(e.org, appID, scan.TriggerPush) // repetido: não entra de novo
	svc.Enqueue(e.org, other.App.ID, scan.TriggerPush)
	waitUntil(t, func() bool { return runs.Load() >= 2 })
	cancel()
	<-done
	if maxRunning.Load() != 1 {
		t.Fatalf("a fila deve analisar um repositório por vez, chegou a %d", maxRunning.Load())
	}
	if runs.Load() != 2 {
		t.Fatalf("análises = %d (o repetido não deveria contar)", runs.Load())
	}

	// varredura diária: só entra quem passou de 23 h sem análise
	svc.Now = func() time.Time { return time.Now().Add(30 * time.Hour) }
	if err := svc.Daily(e.ctx); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(e.ctx)
	done2 := make(chan struct{})
	go func() { svc.Run(ctx2, nil); close(done2) }()
	waitUntil(t, func() bool { return runs.Load() >= 4 })
	cancel2()
	<-done2
}

func TestSubprocessRunnerParsesFindingsAndKillsAboveMemoryLimit(t *testing.T) {
	dir := t.TempDir()
	ok := scan.SubprocessRunner{Exe: "/bin/sh", Args: []string{"-c", `echo '[{"ruleId":"r1","description":"d","file":"a.py","line":3}]'`, "sh"}}
	got, err := ok.Run(context.Background(), dir)
	if err != nil || len(got) != 1 || got[0].RuleID != "r1" || got[0].Line != 3 {
		t.Fatalf("subprocesso = %+v %v", got, err)
	}
	if _, err := (scan.SubprocessRunner{Exe: "/bin/sh", Args: []string{"-c", "exit 3", "sh"}}).Run(context.Background(), dir); err == nil {
		t.Fatal("código de saída diferente de zero deve falhar")
	}
	if _, err := (scan.SubprocessRunner{Exe: "/bin/sh", Args: []string{"-c", "echo lixo", "sh"}}).Run(context.Background(), dir); err == nil {
		t.Fatal("saída inválida deve falhar")
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 indisponível para o teste de memória")
	}
	hog := scan.SubprocessRunner{Exe: "/usr/bin/python3", Args: []string{"-c", "import time\nx = bytearray(200*1024*1024)\nfor i in range(0, len(x), 4096): x[i] = 1\ntime.sleep(10)", "x"},
		MemLimit: 64 << 20, Poll: 20 * time.Millisecond}
	start := time.Now()
	if _, err := hog.Run(context.Background(), dir); !errors.Is(err, scan.ErrMemoryLimit) {
		t.Fatalf("estouro de memória: %v", err)
	}
	if time.Since(start) > 8*time.Second {
		t.Fatal("o processo deveria ser encerrado logo")
	}
}
