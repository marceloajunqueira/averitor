package docker

import (
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
)

// cpuMeter mede o uso de CPU da máquina inteira entre duas leituras de /proc/stat. A primeira leitura só marca o ponto de partida e
// devolve 0; as seguintes devolvem o uso médio desde a anterior. (Este pacote não pode importar internal/metrics, que importa este.)
type cpuMeter struct {
	mu          sync.Mutex
	busy, total uint64
	ok          bool
	read        func() (busy, total uint64, cores int, err error)
}

func (m *cpuMeter) sample() (percent float64, cores int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	read := m.read
	if read == nil {
		read = readProcStat
	}
	busy, total, cores, err := read()
	if err != nil {
		return 0, 0
	}
	if m.ok && total > m.total {
		percent = math.Min(100, float64(busy-m.busy)/float64(total-m.total)*100)
	}
	m.busy, m.total, m.ok = busy, total, true
	return percent, cores
}

func readProcStat() (busy, total uint64, cores int, err error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, 0, err
	}
	busy, total, cores = parseProcStat(string(raw))
	return busy, total, cores, nil
}

// parseProcStat soma os tempos da linha "cpu" (ocupado exclui idle e iowait) e conta as linhas "cpuN".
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
