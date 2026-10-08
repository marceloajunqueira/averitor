package metrics

import (
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ReadHostMemory devolve a memória total e a disponível do servidor, lidas de /proc/meminfo (dentro de um contêiner,
// o Linux mostra a memória da máquina, não a do contêiner).
func ReadHostMemory() (total, available uint64, err error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	total, available = parseMeminfo(string(raw))
	return total, available, nil
}

func parseMeminfo(s string) (total, available uint64) {
	var free uint64
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		case "MemFree:":
			free = kb * 1024
		}
	}
	if available == 0 {
		available = free // kernels antigos não têm MemAvailable
	}
	return total, available
}

// HostCPU mede o uso de CPU da máquina inteira entre duas leituras de /proc/stat.
type HostCPU struct {
	mu          sync.Mutex
	busy, total uint64
	at          time.Time
	pct         float64
	ok          bool
}

// Percent devolve o uso médio da CPU da máquina (0 a 100) desde a leitura anterior e o número de núcleos. A primeira
// chamada mede por um instante curto; chamadas seguidas em menos de 1 s repetem o último valor.
func (h *HostCPU) Percent() (float64, int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	busy, total, cores, err := readProcStat()
	if err != nil {
		return 0, 0, err
	}
	if !h.ok {
		h.busy, h.total, h.at, h.ok = busy, total, time.Now(), true
		time.Sleep(250 * time.Millisecond)
		if busy, total, cores, err = readProcStat(); err != nil {
			return 0, 0, err
		}
	} else if time.Since(h.at) < time.Second {
		return h.pct, cores, nil
	}
	if total > h.total {
		h.pct = math.Min(100, float64(busy-h.busy)/float64(total-h.total)*100)
	}
	h.busy, h.total, h.at = busy, total, time.Now()
	return h.pct, cores, nil
}

func readProcStat() (busy, total uint64, cores int, err error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, 0, err
	}
	busy, total, cores = parseProcStat(string(raw))
	return busy, total, cores, nil
}

// parseProcStat soma os tempos da linha "cpu" (busy exclui idle e iowait) e conta as linhas "cpuN".
func parseProcStat(s string) (busy, total uint64, cores int) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		if f[0] != "cpu" {
			cores++
			continue
		}
		var idle uint64
		for i, v := range f[1:] {
			if i >= 8 { // guest e guest_nice já estão em user e nice
				break
			}
			n, _ := strconv.ParseUint(v, 10, 64)
			total += n
			if i == 3 || i == 4 {
				idle += n
			}
		}
		busy = total - idle
	}
	return busy, total, cores
}

// ReadDisk devolve o tamanho total e o espaço em uso do sistema de arquivos onde está path.
func ReadDisk(path string) (total, used uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)
	return uint64(st.Blocks) * bsize, (uint64(st.Blocks) - uint64(st.Bfree)) * bsize, nil
}
