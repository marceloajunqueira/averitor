package wshosts

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// TenantOnHost é um tenant que usa o servidor, com a conta dos ambientes dele.
type TenantOnHost struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Apps    int    `json:"apps"`
	Running int    `json:"running"`
}

// TenantsOf lista os tenants cujo servidor é o indicado (host_id nulo = o local), com os ambientes e os ligados.
func (s *Store) TenantsOf(ctx context.Context, hostID string) ([]TenantOnHost, error) {
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT t.id, t.slug, t.name,
		        (SELECT COUNT(1) FROM host_placements p WHERE p.tenant_id = t.id),
		        (SELECT COALESCE(SUM(p.running), 0) FROM host_placements p WHERE p.tenant_id = t.id)
		   FROM tenants t WHERE COALESCE(t.host_id, 'local') = ? AND t.state != 'removed' ORDER BY t.name, t.id`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TenantOnHost
	for rows.Next() {
		var x TenantOnHost
		if err := rows.Scan(&x.ID, &x.Slug, &x.Name, &x.Apps, &x.Running); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// TenantHosts implementa platform.HostChooser: escolhe e valida o servidor de um tenant novo.
type TenantHosts struct{ Store *Store }

// Suggest devolve o servidor que aceita tenants novos e tem mais folga de memória reservável (depois disco). Sem servidor remoto
// disponível devolve "" (o tenant usa o servidor local, como sempre).
func (h TenantHosts) Suggest(ctx context.Context) (string, error) {
	hosts, err := h.Store.List(ctx)
	if err != nil {
		return "", err
	}
	type cand struct {
		id        string
		mem, disk int64
	}
	var cands []cand
	remote := false
	for _, x := range hosts {
		if x.Kind == KindRemote && eligible(x) {
			remote = true
		}
		if !eligible(x) {
			continue
		}
		var reserved int64
		if err := h.Store.DB.Read.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(mem_bytes), 0) FROM host_placements WHERE host_id = ? AND state = 'placed' AND (running = 1 OR pending_since IS NOT NULL)`, x.ID).Scan(&reserved); err != nil {
			return "", err
		}
		cands = append(cands, cand{id: x.ID, mem: memCap(x) - baseMem(x) - reserved, disk: diskCap(x) - usedDisk(x)})
	}
	if !remote || len(cands) == 0 {
		return "", nil
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.mem != b.mem {
			return a.mem > b.mem
		}
		if a.disk != b.disk {
			return a.disk > b.disk
		}
		return a.id < b.id
	})
	return cands[0].id, nil
}

// Valid aceita o servidor local e os remotos disponíveis; esvaziando, desativado, inacessível ou perdido não recebem tenants novos.
func (h TenantHosts) Valid(ctx context.Context, hostID string) error {
	x, err := h.Store.Get(ctx, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("servidor inexistente")
		}
		return err
	}
	if !eligible(x) {
		return fmt.Errorf("o servidor não aceita tenants novos")
	}
	return nil
}
