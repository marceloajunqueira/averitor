package tenantlimits

import (
	"context"
	"database/sql"
	"fmt"
)

// Limites na ordem em que são avaliados e gravados em tenant_limit_state.
var limitNames = []string{"memory", "cpu", "disk", "running", "created"}

// Alertas de faixa que o admin do tenant recebe (tipos aceitos pelo banco do tenant).
const (
	KindTenantLimit80  = "tenant_limit_80"
	KindTenantLimit100 = "tenant_limit_100"
)

// AlertsJob avisa quando o consumo de um tenant sobe de faixa (80% e 100% de um limite), uma vez por faixa e por limite. É registrado com
// o agendador por tenant (uma execução por tenant, com o ctx dele); o Run trata só o tenant do contexto.
type AlertsJob struct {
	Store *Store
	// TenantOf devolve o tenant do contexto (vazio = nada a fazer).
	TenantOf func(ctx context.Context) string
	// TenantAlert grava o alerta do admin do tenant (banco do tenant, sob o ctx dele); PlatformAlert grava o alerta da central
	// (tenant_over_limit, com a faixa nos parâmetros). Os dois são opcionais.
	TenantAlert   func(ctx context.Context, tenantID, kind, limit string, band int) error
	PlatformAlert func(ctx context.Context, tenantID, limit string, band int) error
}

// Run compara a faixa atual de cada limite com a última avisada: só subir de faixa alerta; cair rearma (a faixa guardada acompanha).
func (j *AlertsJob) Run(ctx context.Context) error {
	id := j.TenantOf(ctx)
	if id == "" {
		return nil
	}
	v, err := j.Store.View(ctx, id)
	if err != nil {
		return err
	}
	items := map[string]Item{"memory": v.Memory, "cpu": v.CPU, "disk": v.Disk, "running": v.Running, "created": v.Created}
	for _, name := range limitNames {
		band := items[name].Band
		var prev int
		err := j.Store.DB.Read.QueryRowContext(ctx, `SELECT band FROM tenant_limit_state WHERE tenant_id = ? AND "limit" = ?`, id, name).Scan(&prev)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if band == prev {
			continue
		}
		if band > prev {
			if err := j.notify(ctx, id, name, band); err != nil {
				return fmt.Errorf("avisar o limite %s do tenant: %w", name, err)
			}
		}
		if _, err := j.Store.DB.Write.ExecContext(ctx,
			`INSERT INTO tenant_limit_state (tenant_id, "limit", band, updated_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT(tenant_id, "limit") DO UPDATE SET band = excluded.band, updated_at = excluded.updated_at`,
			id, name, band, j.Store.now()); err != nil {
			return err
		}
	}
	return nil
}

func (j *AlertsJob) notify(ctx context.Context, id, limit string, band int) error {
	kind := KindTenantLimit80
	if band >= 100 {
		kind = KindTenantLimit100
	}
	if j.TenantAlert != nil {
		if err := j.TenantAlert(ctx, id, kind, limit, band); err != nil {
			return err
		}
	}
	if j.PlatformAlert != nil {
		return j.PlatformAlert(ctx, id, limit, band)
	}
	return nil
}

// Overcommit é a soma das cotas de memória dos tenants de um servidor quando passa da capacidade dele.
type Overcommit struct {
	HostID         string `json:"hostId"`
	HostName       string `json:"hostName"`
	CommittedBytes int64  `json:"committedBytes"`
	CapacityBytes  int64  `json:"capacityBytes"`
}

// OvercommitOf soma as cotas de memória dos tenants do servidor e devolve o aviso quando passam de mem_total × limite%; nil se cabe,
// se o servidor ainda não informou a memória ou se nenhum tenant tem cota de memória. É só um aviso: nada é bloqueado.
func (s *Store) OvercommitOf(ctx context.Context, hostID string) (*Overcommit, error) {
	var name string
	var total int64
	var pct int
	err := s.DB.Read.QueryRowContext(ctx, `SELECT name, mem_total, mem_limit_pct FROM workspace_hosts WHERE id = ?`, hostID).Scan(&name, &total, &pct)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var mb sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx,
		`SELECT SUM(l.memory_mb) FROM tenant_limits l JOIN tenants t ON t.id = l.tenant_id
		  WHERE l.memory_mb IS NOT NULL AND t.state != 'removed' AND COALESCE(t.host_id, 'local') = ?`, hostID).Scan(&mb); err != nil {
		return nil, err
	}
	capacity := total * int64(pct) / 100
	committed := mb.Int64 * mib
	if total == 0 || committed <= capacity {
		return nil, nil
	}
	return &Overcommit{HostID: hostID, HostName: name, CommittedBytes: committed, CapacityBytes: capacity}, nil
}

// OvercommitJob verifica todos os servidores (job global, uma vez por hora) e avisa a central de cada sobrealocação.
type OvercommitJob struct {
	Store *Store
	Alert func(ctx context.Context, o Overcommit) error
}

// Run confere cada servidor; o alerta da central se desduplica sozinho por 24 horas.
func (j *OvercommitJob) Run(ctx context.Context) error {
	rows, err := j.Store.DB.Read.QueryContext(ctx, `SELECT id FROM workspace_hosts`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, id := range ids {
		o, err := j.Store.OvercommitOf(ctx, id)
		if err != nil {
			return err
		}
		if o != nil && j.Alert != nil {
			if err := j.Alert(ctx, *o); err != nil {
				return err
			}
		}
	}
	return nil
}
