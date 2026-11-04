package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/providers"
)

type opsPublished struct {
	AppID             string `json:"appId"`
	AppName           string `json:"appName"`
	State             string `json:"state"`
	Monitoring        string `json:"monitoring"`
	MonitoringReason  string `json:"monitoringReason"`
	MemBytes          int64  `json:"memBytes"`
	CPUMillis         int64  `json:"cpuMillis"`
	StorageBytes      *int64 `json:"storageBytes"`
	StorageMeasuredAt string `json:"storageMeasuredAt"`
	StorageLimitBytes int64  `json:"storageLimitBytes"`
	StorageBand       int    `json:"storageBand"`
}

func (e *pbEnv) operations(t *testing.T, c *http.Cookie) (int, []opsPublished, map[string]json.RawMessage) {
	t.Helper()
	rr := e.call("GET", "/api/v1/operations", c, nil)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(rr.Body.Bytes(), &raw)
	var pubs []opsPublished
	_ = json.Unmarshal(raw["publishedApps"], &pubs)
	return rr.Code, pubs, raw
}

// collect faz o que o coletor faz num tick para o app: lê o consumo e grava a amostra do minuto.
func (e *pbEnv) collect(t *testing.T) {
	t.Helper()
	if e.col == nil {
		e.col = &metrics.Collector{DB: e.d, Apps: e.svc.Apps, Settings: e.svc.Settings, Published: e.svc, Now: func() time.Time { return e.now },
			Stats:      func(context.Context, string) (*metrics.Stats, error) { return &metrics.Stats{}, nil },
			ReadServer: func() (uint64, uint64, error) { return 1, 1, nil }}
	}
	if err := e.col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOperationsPublishedAppsEmptyWithoutManagedApps(t *testing.T) {
	e := newPbEnv(t, false)
	if _, err := e.d.Write.Exec(`UPDATE apps SET publisher_ref = '' WHERE id = ?`, e.app.App); err != nil {
		t.Fatal(err)
	}
	code, pubs, raw := e.operations(t, e.admin)
	if code != 200 || len(pubs) != 0 || string(raw["publishedApps"]) != "[]" {
		t.Fatalf("sem apps publicados = %d %s", code, raw["publishedApps"])
	}
	if _, ok := raw["server"]; !ok {
		t.Fatal("o standalone continua com o servidor")
	}
}

func TestOperationsPublishedAppsConsumptionStorageAndBands(t *testing.T) {
	e := newPbEnv(t, false)
	e.pub.usageState, e.pub.usageMem, e.pub.usageCPU = providers.UsageRunning, 256<<20, 0
	e.docker.size = 4400 << 20 // 4,3 GB de 5 GB: faixa 80
	if _, _, err := e.svc.Measure(context.Background(), e.org, e.app.App, true); err != nil {
		t.Fatal(err)
	}
	e.collect(t)
	e.now = e.now.Add(time.Minute)
	e.pub.usageCPU = 30_000_000_000 // 30 s de CPU em 60 s = 500 millicores
	e.collect(t)

	code, pubs, _ := e.operations(t, e.admin)
	if code != 200 || len(pubs) != 1 {
		t.Fatalf("publishedApps = %d %+v", code, pubs)
	}
	p := pubs[0]
	if p.AppID != e.app.App || p.State != "running" || p.Monitoring != "ok" || p.MonitoringReason != "" || p.MemBytes != 256<<20 || p.CPUMillis != 500 {
		t.Fatalf("consumo = %+v", p)
	}
	if p.StorageBytes == nil || *p.StorageBytes != 4400<<20 || p.StorageMeasuredAt == "" || p.StorageLimitBytes != 5<<30 || p.StorageBand != 80 {
		t.Fatalf("armazenamento = %+v", p)
	}

	// 100%: a faixa sobe
	e.docker.size = 6 << 30
	if _, _, err := e.svc.Measure(context.Background(), e.org, e.app.App, true); err != nil {
		t.Fatal(err)
	}
	if _, pubs, _ := e.operations(t, e.admin); pubs[0].StorageBand != 100 {
		t.Fatalf("faixa = %d", pubs[0].StorageBand)
	}

	// app parado: memória e CPU zeradas, o armazenamento segue com a hora da medição
	e.pub.usageState = providers.UsageStopped
	e.now = e.now.Add(time.Minute)
	e.collect(t)
	if _, pubs, _ := e.operations(t, e.admin); pubs[0].State != "stopped" || pubs[0].MemBytes != 0 || pubs[0].CPUMillis != 0 || pubs[0].Monitoring != "ok" || pubs[0].StorageBytes == nil {
		t.Fatalf("parado = %+v", pubs[0])
	}
}

func TestOperationsPublishedAppsWithoutMonitoringNeverInventValues(t *testing.T) {
	e := newPbEnv(t, false)

	// antes da primeira leitura: sem monitoramento, "aguardando"
	if _, pubs, _ := e.operations(t, e.admin); len(pubs) != 1 || pubs[0].Monitoring != "unavailable" || pubs[0].MonitoringReason != "pending" || pubs[0].MemBytes != 0 {
		t.Fatalf("antes da coleta = %+v", pubs)
	}

	// o app está em outro servidor
	e.pub.usageErr = providers.ErrNotLocal
	e.collect(t)
	if _, pubs, _ := e.operations(t, e.admin); pubs[0].Monitoring != "unavailable" || pubs[0].MonitoringReason != "not_found_here" || pubs[0].MemBytes != 0 || pubs[0].CPUMillis != 0 {
		t.Fatalf("outro servidor = %+v", pubs[0])
	}

	// leitura boa e depois o tempo passa sem nova amostra: o valor antigo some
	e.pub.usageErr, e.pub.usageState, e.pub.usageMem = nil, providers.UsageRunning, 100<<20
	e.collect(t)
	if _, pubs, _ := e.operations(t, e.admin); pubs[0].Monitoring != "ok" || pubs[0].MemBytes != 100<<20 {
		t.Fatalf("leitura boa = %+v", pubs[0])
	}
	e.now = e.now.Add(10 * time.Minute)
	if _, pubs, _ := e.operations(t, e.admin); pubs[0].Monitoring != "unavailable" || pubs[0].MonitoringReason != "stale" || pubs[0].MemBytes != 0 {
		t.Fatalf("amostra antiga = %+v", pubs[0])
	}
}

func TestOperationsPublishedHistoryAndAccess(t *testing.T) {
	e := newPbEnv(t, false)
	e.pub.usageState, e.pub.usageMem = providers.UsageRunning, 64<<20
	for i := 0; i < 3; i++ {
		e.collect(t)
		e.now = e.now.Add(time.Minute)
	}
	rr := e.call("GET", "/api/v1/operations/history?scope=published&appId="+e.app.App, e.admin, nil)
	var series []struct {
		TS       string `json:"ts"`
		Scope    string `json:"scope"`
		MemBytes int64  `json:"memBytes"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &series)
	if rr.Code != 200 || len(series) != 3 || series[0].Scope != "published" || series[0].MemBytes != 64<<20 || series[0].TS >= series[2].TS {
		t.Fatalf("série = %d %s", rr.Code, rr.Body.String())
	}
	// sem escopo, o histórico de antes não ganha os apps publicados
	rr = e.call("GET", "/api/v1/operations/history", e.admin, nil)
	var all []struct{ Scope string }
	_ = json.Unmarshal(rr.Body.Bytes(), &all)
	for _, s := range all {
		if s.Scope == "published" {
			t.Fatal("o histórico sem escopo não deve trazer os apps publicados")
		}
	}
	if rr := e.call("GET", "/api/v1/operations/history?scope=outro", e.admin, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("escopo inválido = %d", rr.Code)
	}
	// só administrador
	if rr := e.call("GET", "/api/v1/operations", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("membro comum = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/operations/history?scope=published&appId="+e.app.App, e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("histórico para membro comum = %d", rr.Code)
	}
}

func TestOperationsPublishedStorageRefreshAndOverLimitAlert(t *testing.T) {
	e := newPbEnv(t, false)
	e.pub.usageState = providers.UsageRunning
	e.docker.size = 6 << 30 // acima dos 5 GB
	e.svc.Now = func() time.Time { return e.now }
	e.collect(t) // primeira medição + alerta ao cruzar 100%
	var n int
	_ = e.d.Read.QueryRow(`SELECT COUNT(1) FROM alerts WHERE kind = 'published_backup_over_limit' AND app_id = ?`, e.app.App).Scan(&n)
	if n != 1 {
		t.Fatalf("alertas = %d, quero 1", n)
	}
	// dentro da hora não mede de novo
	e.docker.size = 1 << 20
	e.now = e.now.Add(10 * time.Minute)
	e.collect(t)
	if _, pubs, _ := e.operations(t, e.admin); *pubs[0].StorageBytes != 6<<30 {
		t.Fatalf("a medição só se repete depois de 1 h: %d", *pubs[0].StorageBytes)
	}
	// depois de 1 h mede de novo e a faixa volta
	e.now = e.now.Add(61 * time.Minute)
	e.collect(t)
	if _, pubs, _ := e.operations(t, e.admin); *pubs[0].StorageBytes != 1<<20 || pubs[0].StorageBand != 0 {
		t.Fatalf("nova medição = %+v", pubs[0])
	}
}
