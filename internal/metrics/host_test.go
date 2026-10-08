package metrics

import "testing"

func TestParseMeminfoReadsTotalAndAvailable(t *testing.T) {
	total, avail := parseMeminfo("MemTotal:       23068672 kB\nMemFree:         1048576 kB\nMemAvailable:   16777216 kB\nBuffers: 1 kB\n")
	if total != 22<<30 || avail != 16<<30 {
		t.Fatalf("total=%d available=%d", total, avail)
	}
	if _, avail = parseMeminfo("MemTotal: 1024 kB\nMemFree: 512 kB\n"); avail != 512<<10 {
		t.Fatalf("sem MemAvailable deve usar MemFree: %d", avail)
	}
}

func TestParseProcStatSumsBusyAndCountsCores(t *testing.T) {
	busy, total, cores := parseProcStat("cpu  100 10 50 800 20 5 15 0 7 0\ncpu0 50 5 25 400 10 2 8 0 0 0\ncpu1 50 5 25 400 10 3 7 0 0 0\nintr 1\n")
	if total != 1000 || busy != 180 || cores != 2 {
		t.Fatalf("busy=%d total=%d cores=%d", busy, total, cores)
	}
}

func TestReadDiskReportsTotalAndUsedForAPath(t *testing.T) {
	total, used, err := ReadDisk(t.TempDir())
	if err != nil || total == 0 || used > total {
		t.Fatalf("total=%d used=%d err=%v", total, used, err)
	}
}
