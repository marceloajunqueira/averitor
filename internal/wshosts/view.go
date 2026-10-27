package wshosts

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Usage é a memória ou o disco de um host: total, usado de verdade, reservado pelos ambientes e o limite de segurança.
type Usage struct {
	Total    int64 `json:"total"`
	Used     int64 `json:"used"`
	Reserved int64 `json:"reserved"`
	LimitPct int   `json:"limitPct"`
	Limit    int64 `json:"limit"`
}

// View é um host como a operação o vê (nunca inclui credenciais).
type View struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Address       string `json:"address,omitempty"`
	State         string `json:"state"`    // o estado exibido: available, disabled, draining, unreachable ou lost
	RawState      string `json:"rawState"` // o estado guardado
	AcceptsNew    bool   `json:"acceptsNew"`
	Reason        string `json:"reason,omitempty"`
	Since         string `json:"since,omitempty"`
	AgentVersion  string `json:"agentVersion,omitempty"`
	APIVersion    int    `json:"apiVersion,omitempty"`
	Compatible    bool   `json:"compatible"`
	DockerVersion string `json:"dockerVersion,omitempty"`
	Arch          string `json:"arch,omitempty"`
	Memory        Usage  `json:"memory"`
	Disk          Usage  `json:"disk"`
	// CPUs e CPUPercent: núcleos do servidor e uso médio entre as duas últimas verificações; CPUs 0 = agente antigo (a tela mostra "—").
	AllowedOrigins []string `json:"allowedOrigins,omitempty"`
	CPUs           int      `json:"cpus"`
	CPUPercent     float64  `json:"cpuPercent"`
	ImageRef       string   `json:"imageRef,omitempty"`
	ImageDigest    string   `json:"imageDigest,omitempty"`
	Environments   int      `json:"environments"`
	Running        int      `json:"running"`
	CheckedAt      string   `json:"checkedAt,omitempty"`
	// Tenants é a quantidade de tenants que usam este servidor e TenantList, quais (só no multi-tenant).
	Tenants    int            `json:"tenants"`
	TenantList []TenantOnHost `json:"tenantList,omitempty"`
}

// ViewOf monta a visão de um host com os totais das colocações.
func ViewOf(h *Host, envs, running int, memReserved, diskReserved int64) View {
	v := View{
		ID: h.ID, Kind: h.Kind, Name: h.Name, Address: h.Address, State: h.Display(), RawState: h.State,
		AcceptsNew: eligible(h), AgentVersion: h.AgentVersion, APIVersion: h.APIVersion, Compatible: !h.Incompatible(),
		AllowedOrigins: splitOrigins(h.AllowedOrigins), CPUs: h.CPUs, CPUPercent: h.CPUPercent, DockerVersion: h.DockerVersion, Arch: h.Arch, ImageRef: h.ImageRef, ImageDigest: h.ImageDigest, Environments: envs, Running: running, CheckedAt: h.CheckedAt,
		Memory: Usage{Total: h.MemTotal, Used: max(0, h.MemTotal-h.MemAvailable), Reserved: memReserved, LimitPct: h.MemLimitPct, Limit: memCap(h)},
		Disk:   Usage{Total: h.DiskTotal, Used: usedDisk(h), Reserved: diskReserved, LimitPct: h.DiskLimitPct, Limit: diskCap(h)},
	}
	switch h.Display() {
	case StateLost:
		v.Reason, v.Since = h.LostReason, h.LostAt
	case DisplayUnreachable:
		v.Reason, v.Since = h.LastError, h.UnreachableSince
	}
	return v
}

// Overview lista os hosts com os totais de ambientes e reservas. O servidor local ainda sem capacidade conhecida a lê agora.
func (s *Service) Overview(ctx context.Context) ([]View, error) {
	if err := s.Store.EnsureLocal(ctx); err != nil {
		return nil, err
	}
	s.refreshLocal(ctx)
	hosts, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(hosts))
	for _, h := range hosts {
		v, err := s.view(ctx, h)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ViewByID devolve a visão de um host.
func (s *Service) ViewByID(ctx context.Context, id string) (*View, error) {
	h, err := s.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, h)
	return &v, err
}

func (s *Service) view(ctx context.Context, h *Host) (View, error) {
	var envs, running int
	var mem, disk sql.NullInt64
	err := s.Store.DB.Read.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(running), 0), SUM(CASE WHEN running = 1 OR pending_since IS NOT NULL THEN mem_bytes END), SUM(CASE WHEN state IN ('placed', 'moving') THEN disk_bytes END)
		 FROM host_placements WHERE host_id = ?`, h.ID).Scan(&envs, &running, &mem, &disk)
	if err != nil {
		return View{}, err
	}
	v := ViewOf(h, envs, running, mem.Int64, disk.Int64)
	if v.TenantList, err = s.Store.TenantsOf(ctx, h.ID); err != nil {
		return View{}, err
	}
	v.Tenants = len(v.TenantList)
	return v, nil
}

// refreshLocal lê a capacidade do servidor local quando ainda não há leitura recente (a verificação de saúde a mantém atualizada).
func (s *Service) refreshLocal(ctx context.Context) {
	h, err := s.Store.Get(ctx, LocalID)
	if err != nil || s.Router == nil || s.Router.Local == nil {
		return
	}
	if h.CheckedAt != "" {
		if t, err := time.Parse(time.RFC3339, h.CheckedAt); err == nil && time.Since(t) < time.Minute {
			return
		}
	}
	st, err := s.Router.Local.Status(ctx)
	if err != nil || st == nil {
		return
	}
	_ = s.Store.RecordStatus(ctx, LocalID, StatusInfo{
		AgentVersion: "local", APIVersion: APIVersion, DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch, MemTotal: st.MemTotal,
		MemAvailable: st.MemAvailable, DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent, ImageRef: st.ImageRef, ImageDigest: st.ImageDigest,
	})
}

// EnvOnHost é um ambiente que vive num host, como a operação o vê.
type EnvOnHost struct {
	TenantID string    `json:"tenantId"`
	AppID    string    `json:"appId"`
	MemBytes int64     `json:"memBytes"`
	Running  bool      `json:"running"`
	State    string    `json:"state"`
	Move     *MoveView `json:"move,omitempty"`
}

// EnvironmentsOf lista os ambientes colocados no host, com o último movimento de cada um quando há.
func (s *Service) EnvironmentsOf(ctx context.Context, hostID string) ([]EnvOnHost, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT tenant_id, app_id, mem_bytes, running, state FROM host_placements WHERE host_id = ? ORDER BY tenant_id, app_id`, hostID)
	if err != nil {
		return nil, err
	}
	var out []EnvOnHost
	for rows.Next() {
		var e EnvOnHost
		var run int
		if err := rows.Scan(&e.TenantID, &e.AppID, &e.MemBytes, &run, &e.State); err != nil {
			rows.Close()
			return nil, err
		}
		e.Running = run == 1
		out = append(out, e)
	}
	rows.Close()
	for i := range out {
		if mv, err := scanMove(s.Store.DB.Read.QueryRowContext(ctx, `SELECT `+moveCols+` FROM host_moves WHERE app_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 1`, out[i].AppID)); err == nil && mv.State != MoveDone {
			out[i].Move = mv
		}
	}
	return out, nil
}

func splitOrigins(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}
