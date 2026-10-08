package appaccess

import (
	"sync"
	"time"
)

// Heartbeats guarda, em memória, o último aviso do gateway e os hosts que ele atendeu (alimenta "recebendo tráfego" e o
// alerta de gateway fora do ar).
type Heartbeats struct {
	mu      sync.Mutex
	last    time.Time
	version int64
	hosts   map[string]time.Time
	Now     func() time.Time
}

func (h *Heartbeats) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Record guarda o aviso do gateway.
func (h *Heartbeats) Record(version int64, hosts map[string]time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last, h.version = h.now(), version
	h.hosts = make(map[string]time.Time, len(hosts))
	for k, v := range hosts {
		h.hosts[k] = v
	}
}

// Alive diz se o gateway avisou nos últimos within.
func (h *Heartbeats) Alive(within time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.last.IsZero() && h.now().Sub(h.last) <= within
}

// Receiving diz se o host foi atendido nos últimos within, segundo o último aviso.
func (h *Heartbeats) Receiving(host string, within time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.hosts[host]
	return ok && h.now().Sub(t) <= within
}

// Version é a versão do snapshot que o gateway disse estar usando.
func (h *Heartbeats) Version() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.version
}
