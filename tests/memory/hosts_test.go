package memory

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const agentBudget = 50 << 20

func heapInUse() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// hostsRound cadastra n agentes falsos, roda uma rodada de verificação e devolve o tempo dela e o heap que ficou em uso.
func hostsRound(t *testing.T, n int) (time.Duration, uint64) {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	if err := store.EnsureLocal(ctx); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	fakes := map[string]*wshoststest.Fake{}
	const gib = int64(1) << 30
	for i := 0; i < n; i++ {
		h := &wshosts.Host{Name: fmt.Sprintf("vps-%02d", i), Address: fmt.Sprintf("https://h%02d.acme.com", i)}
		if err := store.Create(ctx, h); err != nil {
			t.Fatalf("o host %d deveria ser aceito (sem limite imposto): %v", i+1, err)
		}
		_ = store.SetState(ctx, h.ID, wshosts.StateAvailable)
		f := wshoststest.New()
		f.Info.MemTotal, f.Info.MemAvailable, f.Info.DiskTotal, f.Info.DiskFree = 16*gib, 12*gib, 200*gib, 150*gib
		fakes[h.ID] = f
	}
	local := wshoststest.New()
	router := &wshosts.Router{Store: store, Local: local, Dial: func(h *wshosts.Host) (wshosts.HostRuntime, error) {
		mu.Lock()
		defer mu.Unlock()
		return fakes[h.ID], nil
	}}
	health := &wshosts.Health{Store: store, Router: router}

	before := heapInUse()
	start := time.Now()
	if err := health.Run(ctx); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	after := heapInUse()
	hosts, _ := store.List(ctx)
	checked := 0
	for _, h := range hosts {
		if h.Kind == wshosts.KindRemote && h.CheckedAt != "" {
			checked++
		}
	}
	if checked != n {
		t.Fatalf("verificados %d de %d", checked, n)
	}
	if after < before {
		return took, 0
	}
	return took, after - before
}

// FR-027 / SC-007: 10 agentes (e o 11º aceito) cabem na folga de memória, e o custo da verificação cresce de forma
// proporcional ao número de hosts.
func TestHealthRoundWithManyHostsStaysCheapAndProportional(t *testing.T) {
	t10, heap10 := hostsRound(t, 10)
	t11, _ := hostsRound(t, 11)
	t40, heap40 := hostsRound(t, 40)
	t.Logf("rodada: 10 hosts=%v (heap +%dKB), 11 hosts=%v, 40 hosts=%v (heap +%dKB)", t10, heap10>>10, t11, t40, heap40>>10)
	if heap10 > 32<<20 {
		t.Fatalf("10 hosts usam %d MB de heap", heap10>>20)
	}
	// 4× mais hosts pode custar no máximo ~12× (folga para ruído de CI); crescimento quadrático estouraria isto.
	if limit := 12*t10 + 200*time.Millisecond; t40 > limit {
		t.Fatalf("custo não proporcional: 10 hosts=%v, 40 hosts=%v (limite %v)", t10, t40, limit)
	}
}

// O agente é um processo pequeno (menos de 50 MB): sobe com o Docker imitado e atende chamadas de status.
func TestAgentStaysUnderItsMemoryBudget(t *testing.T) {
	bin := buildServer(t)
	dataDir := t.TempDir()
	addr := freePort(t)
	cmd := exec.Command(bin, "agent")
	cmd.Env = append(os.Environ(),
		"AGENT_LISTEN="+addr, "AGENT_TOKEN="+strings.Repeat("t", 40), "DATA_DIR="+dataDir, "DATA_HOST_PATH="+dataDir,
		"DOCKER_HOST=unix://"+fakeDocker(t), "AI_FORWARD_ADDR="+freePort(t), "GOMEMLIMIT=",
	)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	base := "http://" + addr
	deadline := time.Now().Add(30 * time.Second)
	for {
		req, _ := http.NewRequest("GET", base+"/v1/status", nil)
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 40))
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("o agente não respondeu: %v\n%s", err, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	var peak uint64
	for i := 0; i < 300; i++ {
		req, _ := http.NewRequest("GET", base+"/v1/status", nil)
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("t", 40))
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
		if i%50 == 0 {
			peak = max(peak, rssOf(cmd.Process.Pid))
		}
	}
	peak = max(peak, rssOf(cmd.Process.Pid))
	t.Logf("agente: RSS de pico %d MB (orçamento %d MB)", peak>>20, agentBudget>>20)
	if peak == 0 || peak > agentBudget {
		t.Fatalf("RSS do agente = %d MB", peak>>20)
	}
	if p := os.Getenv("MEM_REPORT"); p != "" {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		fmt.Fprintf(f, "%s agente=%dMB\n", time.Now().Format("2006-01-02"), peak>>20)
		f.Close()
	}
}
