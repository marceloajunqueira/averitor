package agent

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
)

// ParseAllow lê AGENT_ALLOW_CIDR: IPs ou CIDRs separados por vírgula (no máximo 16). Vazio desliga a restrição.
var ParseAllow = agentwire.ParseAllow

// OriginOf devolve o endereço de onde o pedido veio. Origem pública vale pelo socket. Se o socket é privado, loopback ou
// *link-local* (o proxy reverso do host, na mesma máquina ou rede), vale o último item do X-Forwarded-For, o que o próprio proxy
// acrescentou: os anteriores vêm do cliente e podem ser forjados. Sem o cabeçalho, vale o socket.
func OriginOf(r *http.Request) netip.Addr { return originFor(r, nil) }

// originFor é OriginOf com a lista de proxies confiáveis: com ela definida (AGENT_TRUSTED_PROXIES), só um par que esteja na lista tem o
// X-Forwarded-For levado em conta; qualquer outro vale pelo socket, e uma máquina da mesma rede privada (ou um contêiner de ambiente
// na rede do Docker) não consegue fingir ser a central. Sem a lista, vale a regra do par privado, loopback ou link-local.
func originFor(r *http.Request, trusted []netip.Prefix) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	sock, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	sock = sock.Unmap()
	isProxy := sock.IsPrivate() || sock.IsLoopback() || sock.IsLinkLocalUnicast()
	if len(trusted) > 0 {
		isProxy = false
		for _, p := range trusted {
			isProxy = isProxy || p.Contains(sock)
		}
	}
	if !isProxy {
		return sock
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return a.Unmap()
		}
		return netip.Addr{} // cabeçalho ilegível: não vale como origem autorizada
	}
	return sock
}

// allowed diz se a origem está na lista; lista vazia autoriza todas.
func allowed(list []netip.Prefix, origin netip.Addr) bool {
	if len(list) == 0 {
		return true
	}
	if !origin.IsValid() {
		return false
	}
	for _, p := range list {
		if p.Contains(origin) {
			return true
		}
	}
	return false
}

// originLog limita o log de origem recusada a uma linha por minuto por origem (e nunca leva o token).
type originLog struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (l *originLog) should(origin string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	if t, ok := l.last[origin]; ok && now.Sub(t) < time.Minute {
		return false
	}
	if len(l.last) > 4096 {
		l.last = map[string]time.Time{}
	}
	l.last[origin] = now
	return true
}
