package aiproxy

import (
	"net"
	"net/http"
	"strings"
	"time"
)

// O proxy de IA pode ter um endereço HTTPS público (os hosts remotos de ambientes o usam, spec 005): credencial inválida
// repetida de uma mesma origem passa a ser bloqueada por um tempo, sem dizer se a credencial existe.
const (
	maxAuthFailures = 30
	authFailWindow  = time.Minute
)

type authFails struct {
	n     int
	reset time.Time
}

// originOf usa o primeiro endereço de X-Forwarded-For (o proxy fica atrás do proxy reverso) ou o do socket.
func originOf(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// authBlocked diz se a origem já passou do limite de falhas de credencial na janela.
func (s *Server) authBlocked(origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.authFail[origin]
	return f != nil && s.now().Before(f.reset) && f.n >= maxAuthFailures
}

// authFailed registra uma credencial inválida da origem.
func (s *Server) authFailed(origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authFail == nil {
		s.authFail = map[string]*authFails{}
	}
	now := s.now()
	f := s.authFail[origin]
	if f == nil || !now.Before(f.reset) {
		f = &authFails{reset: now.Add(authFailWindow)}
		s.authFail[origin] = f
		if len(s.authFail) > 4096 { // nunca cresce sem limite
			for k, v := range s.authFail {
				if !now.Before(v.reset) {
					delete(s.authFail, k)
				}
			}
		}
	}
	f.n++
}
