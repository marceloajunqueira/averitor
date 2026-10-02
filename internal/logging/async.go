// Package logging reúne o que protege o processo de depender da saída de log.
package logging

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// Async escreve em w por uma goroutine própria: se a saída travar (por exemplo, o Docker parado de ler o log do
// contêiner), as linhas excedentes são descartadas em vez de travar quem está logando.
type Async struct {
	w       io.Writer
	ch      chan []byte
	dropped atomic.Int64
	done    chan struct{}
	once    sync.Once
}

// NewAsync cria o escritor com uma fila de size linhas.
func NewAsync(w io.Writer, size int) *Async {
	a := &Async{w: w, ch: make(chan []byte, size), done: make(chan struct{})}
	go a.loop()
	return a
}

func (a *Async) loop() {
	defer close(a.done)
	for line := range a.ch {
		if n := a.dropped.Swap(0); n > 0 {
			_, _ = fmt.Fprintf(a.w, `{"level":"WARN","msg":"linhas de log descartadas porque a saída está lenta","count":%d}`+"\n", n)
		}
		_, _ = a.w.Write(line)
	}
}

// Write enfileira a linha sem bloquear; com a fila cheia, a descarta.
func (a *Async) Write(p []byte) (int, error) {
	line := append([]byte(nil), p...)
	select {
	case a.ch <- line:
	default:
		a.dropped.Add(1)
	}
	return len(p), nil
}

// Close escreve o que está na fila, esperando no máximo wait.
func (a *Async) Close(wait time.Duration) {
	a.once.Do(func() { close(a.ch) })
	select {
	case <-a.done:
	case <-time.After(wait):
	}
}
