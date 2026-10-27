package wshosts

import (
	"context"
	"sort"
)

// Rules são as regras de um tenant sobre os hosts (FR-009): Allow limita os hosts que ele pode usar nas colocações novas
// (vazio = qualquer um) e Exclusive marca hosts reservados a ele. A regra vale só para colocações novas.
type Rules struct {
	TenantID  string   `json:"tenantId"`
	Allow     []string `json:"allow"`
	Exclusive []string `json:"exclusive"`
	// Outside lista os ambientes do tenant que vivem fora da regra (continuam onde estão).
	Outside []OutsideEnv `json:"outside"`
}

// OutsideEnv é um ambiente que está num host fora da regra atual do tenant.
type OutsideEnv struct {
	AppID  string `json:"appId"`
	HostID string `json:"hostId"`
}

// RulesOf lê as regras do tenant e os ambientes dele que estão fora delas.
func (s *Store) RulesOf(ctx context.Context, tenantID string) (*Rules, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT host_id, mode FROM host_tenant_rules WHERE tenant_id = ?`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	r := &Rules{TenantID: tenantID, Allow: []string{}, Exclusive: []string{}, Outside: []OutsideEnv{}}
	for rows.Next() {
		var host, mode string
		if err := rows.Scan(&host, &mode); err != nil {
			return nil, err
		}
		if mode == "allow" {
			r.Allow = append(r.Allow, host)
		} else {
			r.Exclusive = append(r.Exclusive, host)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(r.Allow)
	sort.Strings(r.Exclusive)
	if len(r.Allow) > 0 {
		allowed := map[string]bool{}
		for _, h := range r.Allow {
			allowed[h] = true
		}
		pr, err := s.DB.Read.QueryContext(ctx, `SELECT app_id, host_id FROM host_placements WHERE tenant_id = ? AND state = 'placed' ORDER BY app_id`, tenantID)
		if err != nil {
			return nil, err
		}
		defer pr.Close()
		for pr.Next() {
			var app, host string
			if err := pr.Scan(&app, &host); err != nil {
				return nil, err
			}
			if !allowed[host] {
				r.Outside = append(r.Outside, OutsideEnv{AppID: app, HostID: host})
			}
		}
		return r, pr.Err()
	}
	return r, nil
}

// SetRules grava as regras do tenant: os hosts permitidos e os que ficam exclusivos dele. Os hosts precisam existir. Uma regra
// nova nunca move nem desliga ambiente algum.
func (s *Store) SetRules(ctx context.Context, tenantID string, allow, exclusive []string) error {
	for _, id := range append(append([]string{}, allow...), exclusive...) {
		if _, err := s.Get(ctx, id); err != nil {
			return err
		}
	}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_tenant_rules WHERE tenant_id = ?`, tenantID); err != nil {
		return err
	}
	ins := func(hosts []string, mode string) error {
		seen := map[string]bool{}
		for _, h := range hosts {
			if seen[h] {
				continue
			}
			seen[h] = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_tenant_rules (tenant_id, host_id, mode) VALUES (?, ?, ?)`, tenantID, h, mode); err != nil {
				return err
			}
		}
		return nil
	}
	if err := ins(allow, "allow"); err != nil {
		return err
	}
	if err := ins(exclusive, "exclusive"); err != nil {
		return err
	}
	return tx.Commit()
}
