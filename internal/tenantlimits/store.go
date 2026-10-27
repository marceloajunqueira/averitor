package tenantlimits

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Querier é o que LoadTx precisa de uma conexão ou transação.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store guarda e lê as cotas dos tenants (platform.db).
type Store struct {
	DB  *db.DB
	Now func() time.Time
}

func (s *Store) now() string {
	if s.Now != nil {
		return s.Now().UTC().Format(time.RFC3339Nano)
	}
	return db.Now()
}

// Item é um limite com o uso e o que ainda cabe. Limit e Available são nulos quando não há limite.
type Item struct {
	Used      int64  `json:"used"`
	Limit     *int64 `json:"limit"`
	Available *int64 `json:"available"`
	Band      int    `json:"band"`
}

// Real é o uso real dos ambientes ligados (informativo; nunca decide uma recusa).
type Real struct {
	MemBytes  int64 `json:"memBytes"`
	CPUMillis int64 `json:"cpuMillis"`
}

// View é a cota e o consumo de um tenant como a tela os mostra.
type View struct {
	HasLimits  bool   `json:"hasLimits"`
	Limits     Limits `json:"limits"`
	Memory     Item   `json:"memory"`
	CPU        Item   `json:"cpu"`
	Disk       Item   `json:"disk"`
	Running    Item   `json:"running"`
	Created    Item   `json:"created"`
	Real       Real   `json:"real"`
	OverLimit  bool   `json:"overLimit"`
	MeasuredAt string `json:"measuredAt"`
}

// Get devolve os limites do tenant; sem linha, nenhum limite.
func (s *Store) Get(ctx context.Context, tenantID string) (Limits, error) {
	return getLimits(ctx, s.DB.Read, tenantID)
}

func getLimits(ctx context.Context, q Querier, tenantID string) (Limits, error) {
	var l Limits
	var mem, cpu, disk, run, created sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT memory_mb, cpu_millis, disk_mb, max_running, max_created FROM tenant_limits WHERE tenant_id = ?`, tenantID).
		Scan(&mem, &cpu, &disk, &run, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	l.MemoryMB, l.CPUMillis, l.DiskMB, l.MaxRunning, l.MaxCreated = ptr(mem), ptr(cpu), ptr(disk), ptr(run), ptr(created)
	return l, nil
}

func ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func nullable(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// Put grava os limites (substitui). Todos nulos removem a linha. Valores devem ser inteiros ≥ 1 ou vazios.
func (s *Store) Put(ctx context.Context, tenantID string, l Limits, actor string) error {
	if err := l.Validate(); err != nil {
		return err
	}
	if l.Empty() {
		_, err := s.DB.Write.ExecContext(ctx, `DELETE FROM tenant_limits WHERE tenant_id = ?`, tenantID)
		return err
	}
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT INTO tenant_limits (tenant_id, memory_mb, cpu_millis, disk_mb, max_running, max_created, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(tenant_id) DO UPDATE SET memory_mb = excluded.memory_mb, cpu_millis = excluded.cpu_millis, disk_mb = excluded.disk_mb,
		   max_running = excluded.max_running, max_created = excluded.max_created, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		tenantID, nullable(l.MemoryMB), nullable(l.CPUMillis), nullable(l.DiskMB), nullable(l.MaxRunning), nullable(l.MaxCreated), s.now(), actor)
	return err
}

// reservedSQL soma, por tenant, o que as colocações ligadas (ou com reserva pendente) reservam.
const reservedSQL = `SELECT COALESCE(SUM(mem_bytes), 0), COALESCE(SUM(cpu_millis), 0), COUNT(1) FROM host_placements
  WHERE tenant_id = ? AND app_id <> ? AND state = 'placed' AND (running = 1 OR pending_since IS NOT NULL)`

// LoadTx lê os limites e o uso do tenant para a admissão: reservado (sem o app exceptApp), disco medido e apps criados. Serve a
// uma conexão ou a uma transação, para valer na mesma transação da reserva.
func LoadTx(ctx context.Context, q Querier, tenantID, exceptApp string) (Limits, Usage, error) {
	l, err := getLimits(ctx, q, tenantID)
	if err != nil {
		return l, Usage{}, err
	}
	var u Usage
	if l.Empty() { // sem limite nada precisa ser somado
		return l, u, nil
	}
	if err := q.QueryRowContext(ctx, reservedSQL, tenantID, exceptApp).Scan(&u.ReservedMemBytes, &u.ReservedCPUMillis, &u.Running); err != nil {
		return l, u, err
	}
	err = q.QueryRowContext(ctx, `SELECT disk_bytes, created FROM tenant_usage WHERE tenant_id = ?`, tenantID).Scan(&u.DiskBytes, &u.Created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return l, u, err
	}
	return l, u, nil
}

// View devolve a cota e o consumo de um tenant.
func (s *Store) View(ctx context.Context, tenantID string) (*View, error) {
	l, err := s.Get(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var r reserved
	if err := s.DB.Read.QueryRowContext(ctx, reservedSQL, tenantID, "").Scan(&r.mem, &r.cpu, &r.running); err != nil {
		return nil, err
	}
	var us usageRow
	err = s.DB.Read.QueryRowContext(ctx, `SELECT mem_bytes, cpu_millis, disk_bytes, running, created, measured_at FROM tenant_usage WHERE tenant_id = ?`, tenantID).
		Scan(&us.mem, &us.cpu, &us.disk, &us.running, &us.created, &us.measuredAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return build(l, r, us), nil
}

// Views devolve a visão de todos os tenants que têm limite, uso ou colocação, em uma única passada (a lista da central).
func (s *Store) Views(ctx context.Context) (map[string]*View, error) {
	limits := map[string]Limits{}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT tenant_id, memory_mb, cpu_millis, disk_mb, max_running, max_created FROM tenant_limits`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var mem, cpu, disk, run, created sql.NullInt64
		if err := rows.Scan(&id, &mem, &cpu, &disk, &run, &created); err != nil {
			_ = rows.Close()
			return nil, err
		}
		limits[id] = Limits{MemoryMB: ptr(mem), CPUMillis: ptr(cpu), DiskMB: ptr(disk), MaxRunning: ptr(run), MaxCreated: ptr(created)}
	}
	_ = rows.Close()
	res := map[string]reserved{}
	rows, err = s.DB.Read.QueryContext(ctx, `SELECT tenant_id, COALESCE(SUM(mem_bytes), 0), COALESCE(SUM(cpu_millis), 0), COUNT(1) FROM host_placements
	  WHERE state = 'placed' AND (running = 1 OR pending_since IS NOT NULL) GROUP BY tenant_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var r reserved
		if err := rows.Scan(&id, &r.mem, &r.cpu, &r.running); err != nil {
			_ = rows.Close()
			return nil, err
		}
		res[id] = r
	}
	_ = rows.Close()
	usage := map[string]usageRow{}
	rows, err = s.DB.Read.QueryContext(ctx, `SELECT tenant_id, mem_bytes, cpu_millis, disk_bytes, running, created, measured_at FROM tenant_usage`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var u usageRow
		if err := rows.Scan(&id, &u.mem, &u.cpu, &u.disk, &u.running, &u.created, &u.measuredAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		usage[id] = u
	}
	_ = rows.Close()
	ids := map[string]bool{}
	for id := range limits {
		ids[id] = true
	}
	for id := range res {
		ids[id] = true
	}
	for id := range usage {
		ids[id] = true
	}
	out := make(map[string]*View, len(ids))
	for id := range ids {
		out[id] = build(limits[id], res[id], usage[id])
	}
	return out, nil
}

type reserved struct{ mem, cpu, running int64 }

type usageRow struct {
	mem, cpu, disk, running, created int64
	measuredAt                       string
}

func build(l Limits, r reserved, u usageRow) *View {
	v := &View{HasLimits: !l.Empty(), Limits: l, MeasuredAt: u.measuredAt, Real: Real{MemBytes: u.mem, CPUMillis: u.cpu}}
	set := func(it *Item, used int64, limit *int64, scale int64) {
		it.Used = used
		if limit == nil {
			return
		}
		max := *limit * scale
		it.Limit = &max
		avail := max - used
		if avail < 0 {
			avail = 0
		}
		it.Available = &avail
		it.Band = Band(used, max)
		if it.Band == 100 {
			v.OverLimit = true
		}
	}
	set(&v.Memory, r.mem, l.MemoryMB, mib)
	set(&v.CPU, r.cpu, l.CPUMillis, 1)
	set(&v.Disk, u.disk, l.DiskMB, mib)
	set(&v.Running, r.running, l.MaxRunning, 1)
	set(&v.Created, u.created, l.MaxCreated, 1)
	return v
}
