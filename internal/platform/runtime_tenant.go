package platform

import (
	"context"
	"strings"

	"github.com/averitor/averitor/internal/db"
)

// PublicURL devolve o endereço público do tenant do contexto: no multi-tenant, o subdomínio principal dele, com o mesmo
// esquema da central; no standalone, o PUBLIC_URL da instalação.
func (r *Runtime) PublicURL(ctx context.Context) string {
	if r.Mode != MultiTenant {
		return r.Cfg.PublicURL
	}
	id, ok := db.TenantFrom(ctx)
	if !ok {
		return ""
	}
	return r.TenantURL(id)
}

// TenantURL devolve o endereço público do tenant (vazio se ele não tem endereço principal).
func (r *Runtime) TenantURL(tenantID string) string {
	host := r.Hosts.PrimaryFor(tenantID)
	if host == "" {
		return ""
	}
	scheme := "https"
	if strings.HasPrefix(strings.ToLower(r.Cfg.PublicURL), "http://") {
		scheme = "http"
	}
	return scheme + "://" + host
}

// SecretKey devolve a chave que assina o que o tenant do contexto emite fora do banco (estado do GitHub App e novos
// webhooks): no standalone é a chave mestra da instalação, como sempre foi; no multi-tenant é a derivada dele.
func (r *Runtime) SecretKey(ctx context.Context) []byte {
	if r.Mode != MultiTenant {
		return r.Cfg.SecretKey
	}
	id, ok := db.TenantFrom(ctx)
	if !ok {
		return nil
	}
	return r.Keyring.TenantKey(id)
}

// HookKeys devolve as chaves com que um webhook do tenant pode ter sido assinado: a dele e, se ele veio de uma instalação
// standalone, a chave mestra antiga (os webhooks já cadastrados nos repositórios continuam valendo até serem refeitos).
func (r *Runtime) HookKeys(ctx context.Context) [][]byte {
	if r.Mode != MultiTenant {
		return [][]byte{r.Cfg.SecretKey}
	}
	id, ok := db.TenantFrom(ctx)
	if !ok {
		return nil
	}
	keys := [][]byte{r.Keyring.TenantKey(id)}
	r.mu.Lock()
	legacy := r.legacySessions[id]
	r.mu.Unlock()
	if legacy {
		keys = append(keys, r.Cfg.SecretKey)
	}
	return keys
}

// Refresh relê os tenants e os endereços do platform.db. Serve para o servidor em execução enxergar um tenant criado por outro
// processo (a importação de uma instalação pela linha de comando, por exemplo) sem precisar reiniciar.
func (r *Runtime) Refresh(ctx context.Context) error {
	if _, err := r.loadTenants(ctx); err != nil {
		return err
	}
	return r.Hosts.Reload(ctx)
}
