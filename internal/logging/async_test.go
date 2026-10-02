package logging

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

type blockedWriter struct {
	mu      sync.Mutex
	release chan struct{}
	buf     bytes.Buffer
}

func (b *blockedWriter) Write(p []byte) (int, error) {
	<-b.release
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *blockedWriter) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestAStuckOutputNeverBlocksTheCallerAndDropsAreReported(t *testing.T) {
	out := &blockedWriter{release: make(chan struct{})}
	a := NewAsync(out, 2)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			_, _ = a.Write([]byte("linha\n"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("o log travou quem escreve")
	}
	close(out.release)
	for i := 0; i < 400 && len(a.ch) > 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	_, _ = a.Write([]byte("fim\n"))
	a.Close(2 * time.Second)
	got := out.text()
	if !strings.Contains(got, "fim") || !strings.Contains(got, "descartadas") {
		t.Fatalf("saída = %q", got)
	}
}
