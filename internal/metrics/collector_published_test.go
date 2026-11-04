package metrics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/settings"
)

type fakePublished struct {
	ids      []string
	state    map[string]string
	mem, cpu map[string]uint64
	err      map[string]error
	refresh  map[string]int
	usage    map[string]int
}

func (f *fakePublished) PublishedApps(context.Context, string) ([]string, error) { return f.ids, nil }
func (f *fakePublished) PublishedUsage(_ context.Context, _, id string) (string, uint64, uint64, error) {
	f.usage[id]++
	return f.state[id], f.mem[id], f.cpu[id], f.err[id]
}
func (f *fakePublished) RefreshStorage(_ context.Context, _, id string) (bool, error) {
	f.refresh[id]++
	return true, nil
}

func newPublished(ids ...string) *fakePublished {
	f := &fakePublished{ids: ids, state: map[string]string{}, mem: map[string]uint64{}, cpu: map[string]uint64{}, err: map[string]error{}, refresh: map[string]int{}, usage: map[string]int{}}
	for _, id := range ids {
		f.state[id] = "running"
	}
	return f
}

func TestCollectorPublishedLoop(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	src := newPublished("app-a", "app-b", "app-c")
	now := time.Date(2026, 11, 4, 9, 0, 5, 0, time.UTC)
	col := &Collector{DB: d, Apps: apps.NewRepo(d), Settings: settings.New(d), Published: src, Now: func() time.Time { return now },
		Stats:      func(context.Context, string) (*Stats, error) { return &Stats{}, nil },
		ReadServer: func() (uint64, uint64, error) { return 1, 1, nil }}
	ctx := context.Background()
	count := func(where string) int {
		var n int
		_ = d.Read.QueryRow(`SELECT COUNT(1) FROM metrics_samples WHERE scope = 'published' AND ` + where).Scan(&n)
		return n
	}
	// vários contêineres já chegam somados da fonte; a CPU acumulada vira milésimos entre duas leituras
	src.mem["app-a"], src.cpu["app-a"] = 300<<20, 0
	src.state["app-b"] = "stopped"
	src.err["app-c"] = errors.New("docker fora")

	err := col.Collect(ctx) // 09:00:05
	if err == nil {
		t.Fatal("a falha de um app deve ser devolvida, mas sem impedir os demais")
	}
	if count("workspace_id = 'app-a'") != 1 || count("workspace_id = 'app-b'") != 0 || count("workspace_id = 'app-c'") != 0 {
		t.Fatalf("amostras: a=%d b=%d c=%d", count("workspace_id = 'app-a'"), count("workspace_id = 'app-b'"), count("workspace_id = 'app-c'"))
	}
	if src.usage["app-b"] != 1 || src.usage["app-c"] != 1 {
		t.Fatal("todos os apps devem ser lidos mesmo com uma falha")
	}

	now = now.Add(30 * time.Second) // mesmo minuto: nada novo
	src.cpu["app-a"] = 15_000_000_000
	_ = col.Collect(ctx)
	if count("workspace_id = 'app-a'") != 1 {
		t.Fatal("no máximo uma amostra por minuto")
	}
	now = now.Add(30 * time.Second) // novo minuto, 30 s de CPU em 60 s
	src.cpu["app-a"] = 30_000_000_000
	_ = col.Collect(ctx)
	var mem, cpu int64
	if err := d.Read.QueryRow(`SELECT mem_bytes, cpu_millis FROM metrics_samples WHERE scope = 'published' AND workspace_id = 'app-a' ORDER BY ts DESC LIMIT 1`).Scan(&mem, &cpu); err != nil || mem != 300<<20 || cpu != 500 {
		t.Fatalf("amostra = %d %d %v", mem, cpu, err)
	}

	// app parado depois de ligado: sem amostra nova, e a CPU recomeça do zero ao voltar
	src.state["app-a"] = "stopped"
	now = now.Add(time.Minute)
	_ = col.Collect(ctx)
	if count("workspace_id = 'app-a'") != 2 {
		t.Fatal("app parado não gera amostra")
	}
	src.state["app-a"], src.cpu["app-a"] = "running", 99_000_000_000
	now = now.Add(time.Minute)
	_ = col.Collect(ctx)
	if err := d.Read.QueryRow(`SELECT cpu_millis FROM metrics_samples WHERE scope = 'published' AND workspace_id = 'app-a' ORDER BY ts DESC LIMIT 1`).Scan(&cpu); err != nil || cpu != 0 {
		t.Fatalf("a CPU acumulada de antes da parada não pode virar pico: %d %v", cpu, err)
	}

	// o armazenamento é medido no máximo storageRefreshPerTick apps por tick (a fonte decide a idade)
	if src.refresh["app-a"] == 0 || src.refresh["app-c"] != 0 {
		t.Fatalf("medições de armazenamento por tick = %v", src.refresh)
	}

	// retenção: as amostras dos apps publicados também são podadas aos 7 dias e as de ambiente seguem intactas
	_, _ = d.Write.Exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes) VALUES (?, 'published', 'app-a', 1)`, now.AddDate(0, 0, -8).Format(time.RFC3339Nano))
	_, _ = d.Write.Exec(`INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes) VALUES (?, 'workspace', 'ws1', 2)`, now.Add(-time.Hour).Format(time.RFC3339Nano))
	now = now.Add(2 * time.Hour)
	_ = col.Collect(ctx)
	if count("mem_bytes = 1") != 0 {
		t.Fatal("amostra publicada fora da retenção deveria ter sido apagada")
	}
	var ws int
	_ = d.Read.QueryRow(`SELECT COUNT(1) FROM metrics_samples WHERE scope = 'workspace' AND mem_bytes = 2`).Scan(&ws)
	if ws != 1 {
		t.Fatal("amostras de ambiente dentro da retenção devem permanecer")
	}
	_ = org
}

func TestCollectorWithoutPublishedSourceKeepsWorking(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.SeedOrg(t, d)
	col := &Collector{DB: d, Apps: apps.NewRepo(d), Settings: settings.New(d), Now: time.Now,
		Stats:      func(context.Context, string) (*Stats, error) { return &Stats{}, nil },
		ReadServer: func() (uint64, uint64, error) { return 1, 1, nil }}
	if err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
}
