package platform

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Erros de resolução de host.
var (
	ErrUnknownHost     = errors.New("host desconhecido")
	ErrTenantRemoved   = errors.New("tenant removido")
	ErrCentralHost     = errors.New("o host da central não é de um tenant")
	ErrTenantSuspended = errors.New("tenant suspenso")
)

// HostClass diz de quem é um host.
type HostClass int

// Classes de host.
const (
	ClassUnknown HostClass = iota
	ClassCentral
	ClassTenant
)

// TenantRef é o que o índice de hosts sabe de um tenant.
type TenantRef struct {
	ID    string
	Slug  string
	Name  string
	State string
	// Primary é o endereço principal do tenant.
	Primary string
	// Alias é verdadeiro quando o host consultado é um endereço antigo que ainda redireciona ao Primary.
	Alias bool
}

type hostEntry struct {
	ref     TenantRef
	alias   bool
	expires time.Time // zero = sem validade
}

// HostIndex mantém em memória o mapa host → tenant (de platform.db) e reconhece o host da central.
type HostIndex struct {
	plat    *db.DB
	central string
	now     func() time.Time

	mu      sync.RWMutex
	hosts   map[string]hostEntry
	primary map[string]string // tenant → endereço principal
	states  map[string]string // tenant → estado
}

// NewHostIndex cria o índice; centralHost é o host da central (host de PUBLIC_URL), vazio no standalone.
func NewHostIndex(plat *db.DB, centralHost string) *HostIndex {
	return &HostIndex{plat: plat, central: NormalizeHost(centralHost), now: time.Now, hosts: map[string]hostEntry{}}
}

// NormalizeHost põe o host em minúsculas e tira a porta e o ponto final.
func NormalizeHost(hostport string) string {
	h := strings.TrimSpace(hostport)
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

// Reload relê os tenants e os hosts; chamada a cada mudança (criar, suspender, renomear, remover).
func (h *HostIndex) Reload(ctx context.Context) error {
	rows, err := h.plat.Read.QueryContext(ctx, `
		SELECT th.host, th.kind, th.expires_at, t.id, t.slug, t.name, t.state,
		       COALESCE((SELECT p.host FROM tenant_hosts p WHERE p.tenant_id = t.id AND p.kind = 'primary'), '')
		FROM tenant_hosts th JOIN tenants t ON t.id = th.tenant_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	next := map[string]hostEntry{}
	primaries, states := map[string]string{}, map[string]string{}
	for rows.Next() {
		var host, kind, id, slug, name, state, primary string
		var expires *string
		if err := rows.Scan(&host, &kind, &expires, &id, &slug, &name, &state, &primary); err != nil {
			return err
		}
		e := hostEntry{ref: TenantRef{ID: id, Slug: slug, Name: name, State: state, Primary: primary}, alias: kind == "alias"}
		e.ref.Alias = e.alias
		if expires != nil && *expires != "" {
			if t, err := time.Parse(time.RFC3339Nano, *expires); err == nil {
				e.expires = t
			}
		}
		next[NormalizeHost(host)] = e
		states[id] = state
		if kind == "primary" {
			primaries[id] = NormalizeHost(host)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	h.hosts, h.primary, h.states = next, primaries, states
	h.mu.Unlock()
	return nil
}

// PrimaryFor devolve o endereço principal do tenant ("" se não tiver).
func (h *HostIndex) PrimaryFor(tenantID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.primary[tenantID]
}

// Hosts devolve todos os endereços de portal conhecidos: o da central e os dos tenants (inclusive os antigos que ainda redirecionam).
func (h *HostIndex) Hosts() map[string]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string]bool, len(h.hosts)+1)
	for host := range h.hosts {
		out[host] = true
	}
	if h.central != "" {
		out[h.central] = true
	}
	return out
}

// StateOf devolve o estado do tenant ("" se o índice não o conhece).
func (h *HostIndex) StateOf(tenantID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.states[tenantID]
}

// Classify diz de quem é o host; para tenants devolve também a referência. Alias vencido conta como desconhecido.
func (h *HostIndex) Classify(host string) (HostClass, TenantRef) {
	n := NormalizeHost(host)
	if h.central != "" && n == h.central {
		return ClassCentral, TenantRef{}
	}
	h.mu.RLock()
	e, ok := h.hosts[n]
	h.mu.RUnlock()
	if !ok {
		return ClassUnknown, TenantRef{}
	}
	if !e.expires.IsZero() && !h.now().Before(e.expires) {
		return ClassUnknown, TenantRef{}
	}
	return ClassTenant, e.ref
}

// HostResolver resolve o tenant de uma requisição pelo cabeçalho Host; implementa orgctx.Resolver. Tenant suspenso ou em
// remoção resolve normalmente (o portal precisa mostrar "Ambiente suspenso"); a checagem de estado é de quem usa o tenant.
type HostResolver struct{ Index *HostIndex }

// Resolve devolve o id do tenant do host, ou ErrUnknownHost, ErrCentralHost ou ErrTenantRemoved.
func (r HostResolver) Resolve(req *http.Request) (string, error) {
	class, ref := r.Index.Classify(req.Host)
	switch class {
	case ClassCentral:
		return "", ErrCentralHost
	case ClassTenant:
		if ref.State == "removed" {
			return "", ErrTenantRemoved
		}
		return ref.ID, nil
	}
	return "", ErrUnknownHost
}
