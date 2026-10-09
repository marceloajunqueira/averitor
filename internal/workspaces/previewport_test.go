package workspaces

import "testing"

const sampleProc = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:3419 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0 100 0 0 10 0
   1: 0100007F:1388 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2 1 0 100 0 0 10 0
   2: 0100007F:1F90 0100007F:D000 01 00000000:00000000 00:00000000 00000000  1000        0 3 1 0 100 0 0 10 0
   3: 0100007F:0539 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 4 1 0 100 0 0 10 0
   0: 00000000000000000000000000000000:0539 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 5 1 0 100 0 0 10 0
   1: 00000000000000000000000001000000:1B58 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 6 1 0 100 0 0 10 0
   2: 0000000000000000FFFF00000100007F:1771 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 7 1 0 100 0 0 10 0
`

func TestParseListenersReadsOnlyListeningSocketsAndTheirReach(t *testing.T) {
	got := map[int]bool{}
	for _, l := range parseListeners(sampleProc) {
		if _, dup := got[l.port]; dup {
			t.Errorf("porta repetida %d", l.port)
		}
		got[l.port] = l.loopback
	}
	want := map[int]bool{
		13337: false, // 0.0.0.0
		5000:  true,  // 127.0.0.1
		1337:  false, // 0.0.0.0 em IPv4 e IPv6 (0x0539): vale o mais aberto
		7000:  true,  // ::1
		6001:  true,  // ::ffff:127.0.0.1
	}
	if len(got) != len(want) {
		t.Fatalf("portas = %v", got)
	}
	for p, lo := range want {
		if v, ok := got[p]; !ok || v != lo {
			t.Errorf("porta %d: loopback=%v (esperava %v), achada=%v", p, v, lo, ok)
		}
	}
}

func TestReadHintOnlyAcceptsAppPorts(t *testing.T) {
	for in, want := range map[string]int{
		`{"port": 5000}`: 5000, ` {"port":8080}\n`: 0, "": 0, `{"port": 13337}`: 0, `{"port": 80}`: 0, `{"port": 70000}`: 0, `não é json`: 0,
	} {
		if got := readHint(in); got != want {
			t.Errorf("%q = %d, esperava %d", in, got, want)
		}
	}
}
