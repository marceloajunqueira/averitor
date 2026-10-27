package docker

import "testing"

const procStat1 = `cpu  100 0 100 700 100 0 0 0 0 0
cpu0 50 0 50 350 50 0 0 0 0 0
cpu1 50 0 50 350 50 0 0 0 0 0
intr 12345
`

// 200 de ocupado (user+system) e 800 de ocioso (idle+iowait), mais 300 ocupados e 100 ociosos na segunda leitura.
const procStat2 = `cpu  300 0 200 750 150 0 0 0 0 0
cpu0 150 0 100 375 75 0 0 0 0 0
cpu1 150 0 100 375 75 0 0 0 0 0
`

func TestParseProcStatCountsCoresAndBusyTime(t *testing.T) {
	busy, total, cores := parseProcStat(procStat1)
	if busy != 200 || total != 1000 || cores != 2 {
		t.Fatalf("busy=%d total=%d cores=%d", busy, total, cores)
	}
}

func TestCPUMeterFirstReadIsZeroAndTheNextIsTheAverageSinceTheLast(t *testing.T) {
	reads := []string{procStat1, procStat2, procStat2}
	i := 0
	m := &cpuMeter{read: func() (uint64, uint64, int, error) {
		b, tot, c := parseProcStat(reads[i])
		i++
		return b, tot, c, nil
	}}
	if pct, cores := m.sample(); pct != 0 || cores != 2 {
		t.Fatalf("a primeira leitura devolve 0: %v %d", pct, cores)
	}
	// entre as leituras: ocupado 200 → 500 (+300) e total 1000 → 1400 (+400): 75%
	if pct, _ := m.sample(); pct != 75 {
		t.Fatalf("uso = %v, esperado 75", pct)
	}
	if pct, _ := m.sample(); pct != 0 { // nada mudou
		t.Fatalf("sem diferença = %v", pct)
	}
}

func TestCPUMeterReadFailureIsZero(t *testing.T) {
	m := &cpuMeter{read: func() (uint64, uint64, int, error) { return 0, 0, 0, errTest }}
	if pct, cores := m.sample(); pct != 0 || cores != 0 {
		t.Fatalf("%v %d", pct, cores)
	}
}

var errTest = testErr("falha")

type testErr string

func (e testErr) Error() string { return string(e) }
