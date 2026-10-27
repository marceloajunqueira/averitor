package memory

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

// streamHost é um host cuja pasta de dados de um app é gerada na hora (um arquivo grande de zeros) e cuja importação só confere e
// descarta: a movimentação de 2 GB passa pelo *pipe* da central sem que o conteúdo fique na memória (SC-010).
type streamHost struct {
	*wshoststest.Fake
	bytes int64
	moved atomic.Int64
}

func (s *streamHost) ExportData(ctx context.Context, id string, kind docker.Kind, w io.Writer) error {
	if kind != docker.KindData {
		return s.Fake.ExportData(ctx, id, kind, w)
	}
	tw := tar.NewWriter(w)
	if err := tw.WriteHeader(&tar.Header{Name: "dados.bin", Typeflag: tar.TypeReg, Mode: 0o644, Size: s.bytes}); err != nil {
		return err
	}
	chunk := make([]byte, 1<<20)
	for left := s.bytes; left > 0; {
		n := int64(len(chunk))
		if left < n {
			n = left
		}
		if _, err := tw.Write(chunk[:n]); err != nil {
			return err
		}
		left -= n
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return tw.Close()
}

func (s *streamHost) ImportData(_ context.Context, id string, kind docker.Kind, r io.Reader) (*docker.Manifest, error) {
	if kind != docker.KindData {
		return s.Fake.ImportData(context.Background(), id, kind, r)
	}
	c := docker.NewCounter()
	n, err := io.Copy(c, r)
	if err != nil {
		return nil, err
	}
	s.moved.Add(n)
	m, err := c.Finish(nil)
	if err != nil {
		return nil, err
	}
	return &docker.Manifest{Files: m.Files, Bytes: m.Bytes}, nil
}

func (s *streamHost) CommitImport(_ context.Context, id string, kind docker.Kind) error {
	if kind != docker.KindData {
		return s.Fake.CommitImport(context.Background(), id, kind)
	}
	return nil
}

func (s *streamHost) DiscardImport(_ context.Context, id string, kind docker.Kind) error {
	if kind != docker.KindData {
		return s.Fake.DiscardImport(context.Background(), id, kind)
	}
	return nil
}

// stopEnv desliga os ambientes do tenant direto na colocação (o serviço de ambientes real não faz parte deste teste).
type stopEnv struct{ db *db.DB }

func (e stopEnv) StopTenantEnvs(ctx context.Context, tenantID string) error {
	_, err := e.db.Write.ExecContext(ctx, `UPDATE host_placements SET running = 0, pending_since = NULL WHERE tenant_id = ?`, tenantID)
	return err
}
func (stopEnv) AppName(context.Context, string, string) string { return "" }

// SC-010: uma central com 20 tenants e 11 servidores, os jobs de uso, de limites e de saúde rodando e um tenant de 2 GB sendo movido
// pelo pipe fica abaixo de 512 MB, e o custo da rodada é proporcional ao número de servidores.
func TestCentralWithTwentyTenantsElevenHostsAndATwoGiBMoveStaysUnderBudget(t *testing.T) {
	const gib = int64(1) << 30
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(ctx)

	hosts := map[string]wshosts.HostRuntime{}
	var ids []string
	for i := 0; i < 11; i++ {
		h := &wshosts.Host{Name: fmt.Sprintf("vps-%02d", i), Address: fmt.Sprintf("https://h%02d.acme.com", i)}
		if err := store.Create(ctx, h); err != nil {
			t.Fatal(err)
		}
		_ = store.SetState(ctx, h.ID, wshosts.StateAvailable)
		f := wshoststest.New()
		f.Info.MemTotal, f.Info.MemAvailable, f.Info.DiskTotal, f.Info.DiskFree = 16*gib, 12*gib, 400*gib, 300*gib
		hosts[h.ID] = &streamHost{Fake: f, bytes: 2 * gib}
		ids = append(ids, h.ID)
	}
	router := &wshosts.Router{Store: store, Local: wshoststest.New(), Dial: func(h *wshosts.Host) (wshosts.HostRuntime, error) { return hosts[h.ID], nil }}
	health := &wshosts.Health{Store: store, Router: router}

	for i := 0; i < 20; i++ {
		tid := fmt.Sprintf("tenant%02d", i)
		host := ids[i%len(ids)]
		if _, err := plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at, host_id) VALUES (?, ?, ?, 'active', 't', ?)`, tid, tid, tid, host); err != nil {
			t.Fatal(err)
		}
		for a := 0; a < 3; a++ {
			if _, err := plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, cpu_millis, disk_bytes, running, placed_at, updated_at) VALUES (?, ?, ?, ?, 1000, ?, ?, 'x', 'x')`,
				tid, fmt.Sprintf("app%02d%d0000", i, a), host, gib/2, gib, a%2); err != nil {
				t.Fatal(err)
			}
		}
		m, c := int64(2048), int64(4000)
		_ = (&tenantlimits.Store{DB: plat}).Put(ctx, tid, tenantlimits.Limits{MemoryMB: &m, CPUMillis: &c}, "ana")
		_, _ = plat.Write.Exec(`INSERT INTO tenant_usage (tenant_id, mem_bytes, disk_bytes, running, created, measured_at) VALUES (?, ?, ?, 2, 3, 'x')`, tid, gib, 3*gib)
	}

	before := heapInUse()
	peak := before
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				if h := m.HeapAlloc; h > peak {
					peak = h
				}
			}
		}
	}()

	// a rodada de saúde, a leitura da lista (uma passada) e os alertas por tenant
	start := time.Now()
	if err := health.Run(ctx); err != nil {
		t.Fatal(err)
	}
	healthTook := time.Since(start)
	ls := &tenantlimits.Store{DB: plat}
	start = time.Now()
	views, err := ls.Views(ctx)
	if err != nil || len(views) != 20 {
		t.Fatalf("Views = %d %v", len(views), err)
	}
	viewsTook := time.Since(start)
	for i := 0; i < 20; i++ {
		tid := fmt.Sprintf("tenant%02d", i)
		job := &tenantlimits.AlertsJob{Store: ls, TenantOf: func(context.Context) string { return tid }}
		if err := job.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// o tenant00 (3 apps de 2 GB cada: 6 GB) passa pelo pipe da central
	svc := &wshosts.TenantMoveService{Store: store, Router: router, Env: stopEnv{plat}, PollEvery: 20 * time.Millisecond, StallTimeout: 5 * time.Minute}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go svc.Run(runCtx)
	if _, err := svc.Start(ctx, "ana", "tenant00", ids[1]); err != nil {
		t.Fatalf("Start: %v", err)
	}
	moveStart := time.Now()
	for {
		mv, err := svc.Latest(ctx, "tenant00")
		if err == nil && (mv.State == wshosts.TMAwaiting || mv.State == wshosts.TMFailed) {
			if mv.State == wshosts.TMFailed {
				t.Fatalf("a movimentação falhou: %s", mv.Error)
			}
			break
		}
		if time.Since(moveStart) > 10*time.Minute {
			t.Fatal("a movimentação não terminou")
		}
		time.Sleep(100 * time.Millisecond)
	}
	moveTook := time.Since(moveStart)
	close(stop)

	rss := rssOf(os.Getpid())
	t.Logf("SC-010: 20 tenants, 11 hosts: saúde=%v, lista (Views)=%v, movimentação de 6 GB pelo pipe=%v; heap de pico +%d MB; RSS do processo de teste=%d MB", healthTook, viewsTook, moveTook, (peak-before)>>20, rss>>20)
	if peak-before > 256<<20 {
		t.Fatalf("o heap de pico passou de 256 MB: +%d MB", (peak-before)>>20)
	}
	if rss > 512<<20 {
		t.Fatalf("RSS %d MB passou do orçamento de 512 MB", rss>>20)
	}
	if viewsTook > 500*time.Millisecond {
		t.Fatalf("a leitura agregada levou %v", viewsTook)
	}
}
