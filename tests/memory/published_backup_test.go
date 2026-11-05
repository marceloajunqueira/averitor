package memory

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/settings"
)

// peakRSS amostra o RSS deste processo enquanto fn roda e devolve o maior valor visto.
func peakRSS(fn func()) uint64 {
	var mu sync.Mutex
	var peak uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			r := rssOf(os.Getpid())
			mu.Lock()
			if r > peak {
				peak = r
			}
			mu.Unlock()
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	fn()
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	return peak
}

// O backup de um app de 5 GB é feito em fluxo: tar → cifra → conferência, sem carregar o volume na memória (FR-029, princípio I).
// O volume é um arquivo esparso de 5 GB (não ocupa disco) e o arquivo cifrado passa por um pipe até a conferência, também sem disco.
func TestPublishedBackupOfFiveGiBStreamsUnderTheMemoryBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("leva cerca de um minuto")
	}
	const size = 5 << 30
	vol := filepath.Join(t.TempDir(), "0.tar")
	f, err := os.Create(vol)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	base := rssOf(os.Getpid())
	var written int64
	peak := peakRSS(func() {
		pr, pw := io.Pipe()
		errc := make(chan error, 1)
		go func() {
			a, err := pubbackup.OpenArchive(pr, key)
			if err == nil {
				err = a.Verify()
			}
			_, _ = io.Copy(io.Discard, pr) // esvazia o que sobrar para a escrita terminar
			errc <- err
		}()
		cw := &countWriter{w: pw}
		m := pubbackup.Manifest{AppID: "app1", CreatedAt: time.Now().UTC().Format(time.RFC3339), Kind: "manual", Publisher: "coolify"}
		werr := pubbackup.WriteArchive(cw, key, m, []providers.EnvVar{{Name: "A", Value: "b"}}, []pubbackup.VolumeFile{{Mount: providers.Mount{Type: providers.MountVolume, Name: "v", Destination: "/data"}, Path: vol}})
		_ = pw.CloseWithError(werr)
		if werr != nil {
			t.Error(werr)
		}
		if err := <-errc; err != nil {
			t.Error(err)
		}
		written = cw.n
	})
	t.Logf("backup de 5 GiB: arquivo de %d MiB, RSS inicial %d MiB, pico %d MiB", written>>20, base>>20, peak>>20)
	if written < size {
		t.Fatalf("arquivo menor que os dados: %d", written)
	}
	if peak > budget {
		t.Fatalf("RSS de pico %d MiB passou do orçamento de %d MiB", peak>>20, budget>>20)
	}
	if peak > base+128<<20 {
		t.Fatalf("o backup precisa ser em fluxo: o RSS cresceu %d MiB", (peak-base)>>20)
	}
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type bulkPublished struct{ ids []string }

func (b bulkPublished) PublishedApps(context.Context, string) ([]string, error) { return b.ids, nil }
func (b bulkPublished) PublishedUsage(_ context.Context, _, id string) (string, uint64, uint64, error) {
	return "running", 200 << 20, uint64(len(id)) * 1_000_000_000, nil
}
func (b bulkPublished) RefreshStorage(context.Context, string, string) (bool, error) {
	return false, nil
}

// O coletor com 50 apps publicados monitorados cabe no orçamento e grava uma amostra por app e por minuto (FR-029).
func TestCollectorWithFiftyPublishedAppsStaysCheap(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.SeedOrg(t, d)
	ids := make([]string, 50)
	for i := range ids {
		ids[i] = fmt.Sprintf("pub-app-%02d", i)
	}
	now := time.Date(2026, 11, 4, 9, 0, 5, 0, time.UTC)
	col := &metrics.Collector{DB: d, Apps: apps.NewRepo(d), Settings: settings.New(d), Published: bulkPublished{ids}, Now: func() time.Time { return now },
		Stats:      func(context.Context, string) (*metrics.Stats, error) { return &metrics.Stats{}, nil },
		ReadServer: func() (uint64, uint64, error) { return 1, 1, nil }}
	base := rssOf(os.Getpid())
	peak := peakRSS(func() {
		for i := 0; i < 120; i++ { // 1 hora de ticks de 30 s
			if err := col.Collect(context.Background()); err != nil {
				t.Error(err)
				return
			}
			now = now.Add(30 * time.Second)
		}
	})
	var n int
	_ = d.Read.QueryRow(`SELECT COUNT(1) FROM metrics_samples WHERE scope = 'published'`).Scan(&n)
	if n != 50*60 {
		t.Fatalf("amostras = %d, quero 50 apps × 60 minutos", n)
	}
	t.Logf("50 apps por 1 h: RSS inicial %d MiB, pico %d MiB", base>>20, peak>>20)
	if peak > budget || peak > base+64<<20 {
		t.Fatalf("o monitoramento de 50 apps cresceu o RSS de %d para %d MiB", base>>20, peak>>20)
	}
}
