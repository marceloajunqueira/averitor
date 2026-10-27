package tenantlimits

import (
	"errors"
	"testing"
)

func p(v int64) *int64 { return &v }


func TestNoLimitsAlwaysAdmits(t *testing.T) {
	u := Usage{ReservedMemBytes: 99 << 30, ReservedCPUMillis: 99000, Running: 99, DiskBytes: 99 << 40, Created: 99}
	if err := Admit(Limits{}, u, Request{Kind: Start, MemBytes: 1 << 30, CPUMillis: 4000, DiskBytes: 1 << 30}); err != nil {
		t.Fatalf("sem limite: %v", err)
	}
	if err := Admit(Limits{}, u, Request{Kind: Create}); err != nil {
		t.Fatalf("sem limite ao criar: %v", err)
	}
}

func TestEachLimitRefusesAboveAndAcceptsAtTheMaximum(t *testing.T) {
	cases := []struct {
		name  string
		l     Limits
		u     Usage
		r     Request
		limit string
		ok    bool
	}{
		{"running no máximo", Limits{MaxRunning: p(2)}, Usage{Running: 1}, Request{Kind: Start}, "", true},
		{"running estoura", Limits{MaxRunning: p(2)}, Usage{Running: 2}, Request{Kind: Start}, "running", false},
		{"memória igual ao máximo", Limits{MemoryMB: p(4096)}, Usage{ReservedMemBytes: 2048 * mib}, Request{Kind: Start, MemBytes: 2048 * mib}, "", true},
		{"memória estoura", Limits{MemoryMB: p(4096)}, Usage{ReservedMemBytes: 2049 * mib}, Request{Kind: Start, MemBytes: 2048 * mib}, "memory", false},
		{"cpu igual ao máximo", Limits{CPUMillis: p(4000)}, Usage{ReservedCPUMillis: 3000}, Request{Kind: Start, CPUMillis: 1000}, "", true},
		{"cpu estoura", Limits{CPUMillis: p(4000)}, Usage{ReservedCPUMillis: 3500}, Request{Kind: Start, CPUMillis: 1000}, "cpu", false},
		{"criados no máximo", Limits{MaxCreated: p(3)}, Usage{Created: 2}, Request{Kind: Create}, "", true},
		{"criados estoura", Limits{MaxCreated: p(3)}, Usage{Created: 3}, Request{Kind: Create}, "created", false},
		{"criados não vale ao ligar", Limits{MaxCreated: p(1)}, Usage{Created: 5}, Request{Kind: Start}, "", true},
		{"running não vale ao criar", Limits{MaxRunning: p(1)}, Usage{Running: 5}, Request{Kind: Create}, "", true},
	}
	for _, c := range cases {
		err := Admit(c.l, c.u, c.r)
		if c.ok != (err == nil) {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if err != nil && err.Limit != c.limit {
			t.Errorf("%s: limite %q, esperado %q", c.name, err.Limit, c.limit)
		}
	}
}

// O disco é medido, não reservado: recusa só quando o total medido já atingiu o limite e não soma o disco do app que vai ligar.
func TestDiskIsMeasuredNotReserved(t *testing.T) {
	l := Limits{DiskMB: p(1000)}
	if err := Admit(l, Usage{DiskBytes: 999 * mib}, Request{Kind: Start, DiskBytes: 5000 * mib}); err != nil {
		t.Fatalf("abaixo do limite, mesmo com o limite de disco do app maior: %v", err)
	}
	for _, kind := range []Kind{Start, Create} {
		err := Admit(l, Usage{DiskBytes: 1000 * mib}, Request{Kind: kind})
		if err == nil || err.Limit != "disk" || err.Current != 1000*mib || err.Max != 1000*mib {
			t.Fatalf("kind %v no limite: %+v", kind, err)
		}
	}
	if err := Admit(l, Usage{DiskBytes: 1500 * mib}, Request{Kind: Start}); err == nil {
		t.Fatal("acima do limite deveria recusar")
	}
}

func TestLimitSmallerThanOneEnvironmentReportsNeeds(t *testing.T) {
	err := Admit(Limits{MemoryMB: p(1024)}, Usage{}, Request{Kind: Start, MemBytes: 2048 * mib})
	if err == nil || err.Limit != "memory" || err.Needs != 2048*mib || err.Max != 1024*mib || err.Needs <= err.Max {
		t.Fatalf("esperado needs > max: %+v", err)
	}
}

func TestFirstViolationFollowsTheFixedOrder(t *testing.T) {
	l := Limits{MaxRunning: p(1), MemoryMB: p(1), CPUMillis: p(1), DiskMB: p(1), MaxCreated: p(1)}
	u := Usage{Running: 1, ReservedMemBytes: 10 * mib, ReservedCPUMillis: 10, DiskBytes: 10 * mib, Created: 5}
	var order []string
	for i := 0; i < 5; i++ {
		err := Admit(l, u, Request{Kind: Start, MemBytes: mib, CPUMillis: 1})
		if err == nil {
			t.Fatal("deveria recusar")
		}
		order = append(order, err.Limit)
		switch err.Limit {
		case "running":
			l.MaxRunning = nil
		case "memory":
			l.MemoryMB = nil
		case "cpu":
			l.CPUMillis = nil
		case "disk":
			l.DiskMB = nil
		}
		if i == 3 {
			break
		}
	}
	want := []string{"running", "memory", "cpu", "disk"}
	for i, w := range want {
		if order[i] != w {
			t.Fatalf("ordem = %v, esperado começar por %v", order, want)
		}
	}
	if err := Admit(Limits{MaxCreated: p(1), DiskMB: p(1)}, Usage{Created: 5, DiskBytes: 10 * mib}, Request{Kind: Create}); err == nil || err.Limit != "disk" {
		t.Fatalf("ao criar, o disco vem antes dos criados: %+v", err)
	}
}

func TestLimitErrorSatisfiesTheMarkerInterface(t *testing.T) {
	var err error = &LimitError{Limit: "running", Current: 2, Max: 2}
	var le interface{ LimitExceeded() bool }
	if !errors.As(err, &le) || !le.LimitExceeded() {
		t.Fatal("LimitError deveria expor LimitExceeded()")
	}
	if err.Error() == "" {
		t.Fatal("mensagem vazia")
	}
}

func TestBandRoundsToTheWarningLevels(t *testing.T) {
	for _, c := range []struct {
		used, max int64
		want      int
	}{{0, 100, 0}, {79, 100, 0}, {80, 100, 80}, {99, 100, 80}, {100, 100, 100}, {150, 100, 100}, {5, 0, 0}} {
		if got := Band(c.used, c.max); got != c.want {
			t.Errorf("Band(%d, %d) = %d, esperado %d", c.used, c.max, got, c.want)
		}
	}
}

func TestValidateRejectsNonPositiveValues(t *testing.T) {
	if err := (Limits{MemoryMB: p(0)}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("0 deveria ser inválido: %v", err)
	}
	if err := (Limits{MaxRunning: p(-1)}).Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negativo deveria ser inválido: %v", err)
	}
	if err := (Limits{MemoryMB: p(1), CPUMillis: p(1), DiskMB: p(1), MaxRunning: p(1), MaxCreated: p(1)}).Validate(); err != nil {
		t.Fatal(err)
	}
	if !(Limits{}).Empty() || (Limits{MaxCreated: p(1)}).Empty() {
		t.Fatal("Empty() errado")
	}
}
