package diag

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safeBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestSlowAndStuckChecksAreReportedWithoutBlockingOthers(t *testing.T) {
	out := &safeBuf{}
	log := slog.New(slog.NewTextHandler(out, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go Watch(ctx, log, Options{
		Every: 5 * time.Millisecond, Slow: 20 * time.Millisecond, Timeout: 30 * time.Millisecond, Summary: 10 * time.Millisecond,
		Probes: []Probe{
			{Name: "travada", Run: func(context.Context) error { <-stop; return nil }},
			{Name: "rapida", Run: func(context.Context) error { return nil }},
			{Name: "lenta", Run: func(context.Context) error { time.Sleep(40 * time.Millisecond); return nil }},
		},
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s := out.String()
		if strings.Contains(s, "ainda travada") && strings.Contains(s, "checagem de saúde lenta") && strings.Contains(s, "saúde do Craftero") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("faltaram avisos:\n%s", out.String())
}
