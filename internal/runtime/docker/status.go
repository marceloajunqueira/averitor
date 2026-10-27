package docker

import (
	"bufio"
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/moby/moby/client"
)

// Status é a capacidade e o estado de um servidor de ambientes (o que o agente devolve em GET /v1/status).
type Status struct {
	DockerVersion string
	DockerID      string // identifica o servidor: serve para recusar o mesmo servidor cadastrado duas vezes
	Arch          string
	MemTotal      int64
	MemAvailable  int64
	DiskTotal     int64
	DiskFree      int64
	CPUs          int     // núcleos da máquina (0 = desconhecido)
	CPUPercent    float64 // uso médio da CPU da máquina desde a leitura anterior (0 na primeira)
	EnvMemUsed    int64   // soma da memória dos ambientes ligados (o resto é do que não é ambiente: Averitor, Coolify...)
	ImageRef      string  // imagem do ambiente conferida
	ImageDigest   string
}

// Status lê a capacidade do servidor. Docker e imagem são opcionais (o proxy do socket pode negar /info): o que faltar
// fica vazio, nunca vira erro, porque quem decide é a verificação de saúde pelo Ping.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	st := &Status{Arch: runtime.GOARCH}
	if info, err := c.cli.Info(ctx, client.InfoOptions{}); err == nil {
		st.DockerID = info.Info.ID
		if info.Info.ServerVersion != "" {
			st.DockerVersion = info.Info.ServerVersion
		}
		if info.Info.Architecture != "" {
			st.Arch = normalizeArch(info.Info.Architecture)
		}
	} else if v, err := c.cli.ServerVersion(ctx, client.ServerVersionOptions{}); err == nil {
		st.DockerVersion = v.Version
	}
	if total, avail, err := readMeminfo(); err == nil {
		st.MemTotal, st.MemAvailable = int64(total), int64(avail)
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(c.cfg.DataDir, &fs); err == nil {
		st.DiskTotal = int64(fs.Blocks) * int64(fs.Bsize)
		st.DiskFree = int64(fs.Bavail) * int64(fs.Bsize)
	}
	if ref := c.cfg.HelperImage; ref != "" {
		st.ImageRef = ref
		if img, err := c.cli.ImageInspect(ctx, ref); err == nil {
			st.ImageDigest = img.ID
		}
	}
	st.CPUPercent, st.CPUs = c.cpu.sample()
	st.EnvMemUsed = c.envMemory(ctx)
	return st, nil
}

func normalizeArch(a string) string {
	switch strings.ToLower(a) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return strings.ToLower(a)
}

// envMemory soma o uso de memória dos ambientes ligados, com poucas leituras em paralelo e prazo curto; falhas contam zero.
func (c *Client) envMemory(ctx context.Context) int64 {
	runs, err := c.Reconcile(ctx)
	if err != nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		total int64
		slots = make(chan struct{}, 4)
	)
	for _, r := range runs {
		if !r.Running {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func(id string) {
			defer func() { <-slots; wg.Done() }()
			if s, err := c.Stats(ctx, id); err == nil {
				mu.Lock()
				total += int64(s.MemBytes)
				mu.Unlock()
			}
		}(r.AppID)
	}
	wg.Wait()
	return total
}

func readMeminfo() (total, available uint64, err error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "MemTotal":
			total = n << 10
		case "MemAvailable":
			available = n << 10
		}
	}
	return total, available, sc.Err()
}
