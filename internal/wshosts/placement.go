package wshosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/averitor/averitor/internal/tenantlimits"
	"log/slog"
	"sort"
	"sync"
)

// Versões do contrato do agente (contracts/agent-api.md): o agente informa a sua em /v1/status.
const (
	// APIVersion é a versão do contrato que esta central fala.
	APIVersion = 1
	// MinAPIVersion é a mais antiga que a central ainda aceita colocar ambientes.
	MinAPIVersion = 1
)

// AlertFunc cria um alerta da central; nil desliga os alertas (testes).
type AlertFunc func(ctx context.Context, kind, severity, messageKey string, params map[string]any)

// Placement é a ligação entre um ambiente e o host onde ele vive.
type Placement struct {
	TenantID     string
	AppID        string
	HostID       string
	MemBytes     int64
	DiskBytes    int64
	CPUMillis    int64 // CPU reservada (limite efetivo × 1000), base da cota de CPU do tenant
	Running      bool
	PendingSince string
	State        string
	Fresh        bool // criada agora, pela primeira vez que o ambiente liga
}

// PlaceRequest é o que a colocação precisa saber do ambiente que vai ligar.
type PlaceRequest struct {
	TenantID  string
	AppID     string
	MemBytes  int64 // limite de memória efetivo (receita com o override do app)
	CPUMillis int64 // limite de CPU efetivo em milésimos de núcleo
	DiskBytes int64
	Image     string
}

// Placer escolhe o host de cada ambiente por reserva e guarda a colocação (research R4).
type Placer struct {
	Store   *Store
	Runtime func(hostID string) (HostRuntime, error)
	Alert   AlertFunc
	Log     *slog.Logger
	// PerTenant liga a colocação por tenant (multi-tenant, spec 006): todos os ambientes de um tenant ficam no servidor dele
	// (tenants.host_id; nulo = local) e nunca em outro. Desligado (standalone), vale a escolha por ambiente da 005.
	PerTenant bool

	mu sync.Mutex // as escolhas são serializadas: a reserva de uma já vale para a seguinte
}

func (p *Placer) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

func (p *Placer) alert(ctx context.Context, kind, sev, key string, params map[string]any) {
	if p.Alert != nil {
		p.Alert(ctx, kind, sev, key, params)
	}
}

// PlacementOf devolve a colocação do ambiente; sql.ErrNoRows se ainda não foi colocado.
func (s *Store) PlacementOf(ctx context.Context, appID string) (*Placement, error) {
	return scanPlacement(s.DB.Read.QueryRowContext(ctx, placementSelect+` WHERE app_id = ?`, appID))
}

const placementSelect = `SELECT tenant_id, app_id, host_id, mem_bytes, disk_bytes, cpu_millis, running, COALESCE(pending_since, ''), state FROM host_placements`

func scanPlacement(r scanner) (*Placement, error) {
	var p Placement
	var running int
	if err := r.Scan(&p.TenantID, &p.AppID, &p.HostID, &p.MemBytes, &p.DiskBytes, &p.CPUMillis, &running, &p.PendingSince, &p.State); err != nil {
		return nil, err
	}
	p.Running = running == 1
	return &p, nil
}

// Place reserva o host do ambiente. Um ambiente já colocado volta sempre ao mesmo host (sem trocar se ele estiver
// indisponível); um novo vai para o host elegível com maior folga. Sem host que sirva, devolve *NoCapacityError e não altera nada.
// A reserva fica pendente até Confirm; falha no start deve chamar Stopped.
func (p *Placer) Place(ctx context.Context, req PlaceRequest) (*Placement, error) {
	excluded := map[string]bool{}
	for attempt := 0; attempt < 16; attempt++ {
		pl, err := p.reserveSerial(ctx, req, excluded)
		if err != nil {
			return nil, err
		}
		if !pl.Fresh || req.Image == "" || p.Runtime == nil {
			return pl, nil
		}
		// host novo para este ambiente: precisa ter a imagem, ou baixá-la agora (FR-007b)
		rt, err := p.Runtime(pl.HostID)
		if err == nil {
			err = rt.CheckImage(ctx, req.Image)
		}
		if err == nil {
			return pl, nil
		}
		if pl.HostID == LocalID {
			// o servidor local é o comportamento de hoje: a falha da imagem é do próprio start, que a explica melhor
			return pl, nil
		}
		p.log().Warn("o host não tem a imagem e não conseguiu baixá-la", "host", pl.HostID, "err", err)
		p.alert(ctx, "host_image", "medium", "alert.host_image", map[string]any{"host": pl.HostID, "image": req.Image})
		_, _ = p.Store.DB.Write.ExecContext(ctx, `DELETE FROM host_placements WHERE app_id = ?`, req.AppID)
		excluded[pl.HostID] = true
	}
	return nil, &NoCapacityError{Reason: "imagem indisponível nos hosts"}
}

// reserveSerial serializa só a escolha e a reserva: o download da imagem (que pode levar minutos num host novo) roda fora do
// bloqueio, para que um host lento não segure as colocações dos demais. A reserva pendente já conta na carga do host.
func (p *Placer) reserveSerial(ctx context.Context, req PlaceRequest, excluded map[string]bool) (*Placement, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.Store.EnsureLocal(ctx); err != nil {
		return nil, err
	}
	return p.reserve(ctx, req, excluded)
}

type hostLoad struct {
	h           *Host
	reservedMem int64 // soma dos limites de memória dos ambientes ligados (ou ligando) no host, sem o ambiente em questão
}

// reserve escolhe e grava a colocação numa transação (a conexão de escrita é única, então as escolhas se enfileiram).
func (p *Placer) reserve(ctx context.Context, req PlaceRequest, excluded map[string]bool) (*Placement, error) {
	tx, err := p.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	hosts, err := listHostsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	byID := map[string]*Host{}
	remote := false
	for _, h := range hosts {
		byID[h.ID] = h
		if h.Kind == KindRemote && h.State != StateLost {
			remote = true
		}
	}

	// colocação por tenant: movimentação em andamento recusa tudo, e o servidor do tenant é o único candidato
	tenantHost := ""
	if p.PerTenant {
		if moving, err := tenantMovingQ(ctx, tx, req.TenantID); err != nil {
			return nil, err
		} else if moving {
			return nil, &MovingError{}
		}
		var h sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT host_id FROM tenants WHERE id = ?`, req.TenantID).Scan(&h); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		tenantHost = LocalID
		if h.Valid && h.String != "" {
			tenantHost = h.String
		}
	}

	// a cota do tenant vale antes de gastar a capacidade de qualquer servidor, na mesma transação da reserva (sem pedidos que a
	// ultrapassem por corrida); sem linha de limites nada muda
	if l, u, err := tenantlimits.LoadTx(ctx, tx, req.TenantID, req.AppID); err != nil {
		return nil, err
	} else if lerr := tenantlimits.Admit(l, u, tenantlimits.Request{Kind: tenantlimits.Start, AppID: req.AppID, MemBytes: req.MemBytes, CPUMillis: req.CPUMillis, DiskBytes: req.DiskBytes}); lerr != nil {
		return nil, lerr
	}

	// já colocado: volta ao mesmo host
	if cur, err := scanPlacement(tx.QueryRowContext(ctx, placementSelect+` WHERE app_id = ?`, req.AppID)); err == nil {
		h := byID[cur.HostID]
		if h == nil {
			return nil, fmt.Errorf("o host %s do ambiente não existe mais", cur.HostID)
		}
		if h.State == StateLost || cur.State == "lost" {
			return nil, &LostError{HostID: h.ID}
		}
		if cur.State == "moving" {
			return nil, &MovingError{}
		}
		if h.UnreachableSince != "" {
			return nil, &HostUnavailableError{HostID: h.ID}
		}
		if remote || h.Kind == KindRemote {
			load, err := loadOf(ctx, tx, h, req.AppID)
			if err != nil {
				return nil, err
			}
			if ok, why := fits(load, req); !ok {
				p.alert(ctx, "host_capacity", "high", "alert.host_capacity", map[string]any{"host": h.Name, "reason": why})
				return nil, &NoCapacityError{Reason: why}
			}
		}
		now := p.Store.now()
		if _, err := tx.ExecContext(ctx, `UPDATE host_placements SET mem_bytes = ?, disk_bytes = ?, cpu_millis = ?, pending_since = ?, updated_at = ? WHERE app_id = ?`,
			req.MemBytes, req.DiskBytes, req.CPUMillis, now, now, req.AppID); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		cur.MemBytes, cur.DiskBytes, cur.CPUMillis, cur.PendingSince = req.MemBytes, req.DiskBytes, req.CPUMillis, now
		return cur, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	allow, exclusive, err := rulesTx(ctx, tx, req.TenantID)
	if err != nil {
		return nil, err
	}
	if p.PerTenant { // o servidor do tenant substitui as regras permitir/exclusivo da 005
		allow, exclusive = map[string]bool{}, map[string]map[string]bool{}
		th := byID[tenantHost]
		if th == nil {
			return nil, fmt.Errorf("o servidor %s do tenant não existe mais", tenantHost)
		}
		if err := p.tenantHostRefusal(ctx, th, req); err != nil {
			return nil, err
		}
	}
	type cand struct {
		h        *Host
		headroom int64
		disk     int64
	}
	var cands []cand
	var why string
	for _, h := range hosts {
		if excluded[h.ID] || (p.PerTenant && h.ID != tenantHost) || (!p.PerTenant && !eligible(h)) {
			continue
		}
		if len(allow) > 0 && !allow[h.ID] {
			continue
		}
		if x, ok := exclusive[h.ID]; ok && !x[req.TenantID] {
			continue
		}
		// sem host remoto o servidor local mantém exatamente a regra de hoje (memória livre mínima e limite de ambientes
		// ligados, no serviço de ambientes): o limite de segurança por reserva passa a valer com o primeiro host remoto
		if !remote && h.Kind == KindLocal {
			cands = append(cands, cand{h: h})
			continue
		}
		load, err := loadOf(ctx, tx, h, req.AppID)
		if err != nil {
			return nil, err
		}
		if ok, reason := fits(load, req); !ok {
			why = reason
			continue
		}
		cands = append(cands, cand{h: h, headroom: memCap(h) - (baseMem(h) + load.reservedMem + req.MemBytes), disk: diskCap(h) - (usedDisk(h) + req.DiskBytes)})
	}
	if len(cands) == 0 {
		p.alert(ctx, "host_no_capacity", "high", "alert.host_no_capacity", map[string]any{"tenant": req.TenantID})
		return nil, &NoCapacityError{Reason: why}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.headroom != b.headroom {
			return a.headroom > b.headroom
		}
		if a.disk != b.disk {
			return a.disk > b.disk
		}
		return a.h.ID < b.h.ID
	})
	chosen := cands[0].h
	now := p.Store.now()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, cpu_millis, running, pending_since, state, placed_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 0, ?, 'placed', ?, ?)`,
		req.TenantID, req.AppID, chosen.ID, req.MemBytes, req.DiskBytes, req.CPUMillis, now, now, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Placement{TenantID: req.TenantID, AppID: req.AppID, HostID: chosen.ID, MemBytes: req.MemBytes, DiskBytes: req.DiskBytes, CPUMillis: req.CPUMillis, PendingSince: now, State: "placed", Fresh: true}, nil
}

// tenantHostRefusal diz por que o servidor do tenant não pode receber um ambiente agora, com o erro que a 005 já trata: perdido,
// indisponível, desativado ou com agente incompatível. "Esvaziando" e "disponível" aceitam (esvaziar só impede novos tenants).
func (p *Placer) tenantHostRefusal(ctx context.Context, h *Host, req PlaceRequest) error {
	switch {
	case h.State == StateLost:
		return &LostError{HostID: h.ID}
	case h.UnreachableSince != "":
		return &HostUnavailableError{HostID: h.ID}
	case h.State == StateDisabled:
		p.alert(ctx, "host_no_capacity", "high", "alert.host_no_capacity", map[string]any{"tenant": req.TenantID})
		return &NoCapacityError{Reason: "o servidor do tenant está desativado"}
	case h.Kind == KindRemote && (h.APIVersion < MinAPIVersion || h.APIVersion > APIVersion):
		p.alert(ctx, "host_incompatible", "high", "alert.host_incompatible", map[string]any{"host": h.Name})
		return &NoCapacityError{Reason: "o agente do servidor do tenant é de uma versão incompatível"}
	}
	return nil
}

// tenantMovingQ diz se o tenant tem uma movimentação de servidor na fila ou em andamento (manutenção do tenant).
func tenantMovingQ(ctx context.Context, q queryer, tenantID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE tenant_id = ? AND state IN ('queued', 'stopping', 'copying')`, tenantID).Scan(&n)
	return n > 0, err
}

// TenantMoving é a única consulta de "tenant em manutenção": usada pela colocação, pela suspensão e remoção do tenant e pela criação de apps.
func (s *Store) TenantMoving(ctx context.Context, tenantID string) (bool, error) {
	return tenantMovingQ(ctx, s.DB.Read, tenantID)
}

// eligible diz se o host pode receber um ambiente novo: disponível, alcançável e com versão compatível do agente.
// archMismatch diz se dois servidores têm arquiteturas de CPU conhecidas e diferentes. Os arquivos de um ambiente trazem binários
// nativos (node_modules, ambientes Python, builds), então copiar dados entre arquiteturas os deixaria quebrados; o código no Git não é afetado.
func archMismatch(a, b *Host) bool {
	return a.Arch != "" && b.Arch != "" && a.Arch != b.Arch
}

func eligible(h *Host) bool {
	if h.State != StateAvailable || h.UnreachableSince != "" {
		return false
	}
	if h.Kind == KindRemote && (h.APIVersion < MinAPIVersion || h.APIVersion > APIVersion) {
		return false
	}
	return true
}

// Incompatible diz se o agente do host fala uma versão do contrato que a central não aceita.
func (h *Host) Incompatible() bool {
	return h.Kind == KindRemote && h.APIVersion != 0 && (h.APIVersion < MinAPIVersion || h.APIVersion > APIVersion)
}

func memCap(h *Host) int64 {
	c := h.MemTotal * int64(h.MemLimitPct) / 100
	if c > h.MemTotal { // nunca acima da memória física, qualquer que seja o limite
		c = h.MemTotal
	}
	return c
}

func diskCap(h *Host) int64 { return h.DiskTotal * int64(h.DiskLimitPct) / 100 }

// baseMem é a memória em uso que não é de ambiente (Averitor, Coolify, sistema).
func baseMem(h *Host) int64 {
	b := h.MemTotal - h.MemAvailable - h.EnvMemUsed
	if b < 0 {
		return 0
	}
	return b
}

func usedDisk(h *Host) int64 {
	if u := h.DiskTotal - h.DiskFree; u > 0 {
		return u
	}
	return 0
}

// fits confere a reserva de memória e o disco do host (FR-007a). O uso real já no limite também recusa.
func fits(l hostLoad, req PlaceRequest) (bool, string) {
	h := l.h
	if h.MemTotal == 0 {
		return false, "o host ainda não informou a memória"
	}
	if base, c := baseMem(h)+l.reservedMem+req.MemBytes, memCap(h); base > c {
		return false, "memória reservada acima do limite de segurança"
	}
	if real := h.MemTotal - h.MemAvailable; real >= memCap(h) {
		return false, "uso real de memória no limite de segurança"
	}
	if h.DiskTotal > 0 {
		if usedDisk(h)+req.DiskBytes > diskCap(h) {
			return false, "disco no limite de segurança"
		}
	}
	return true, ""
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func listHostsTx(ctx context.Context, q queryer) ([]*Host, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+hostCols+` FROM workspace_hosts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func loadOf(ctx context.Context, q queryer, h *Host, exceptApp string) (hostLoad, error) {
	var mem sql.NullInt64
	err := q.QueryRowContext(ctx,
		`SELECT SUM(mem_bytes) FROM host_placements WHERE host_id = ? AND app_id <> ? AND state = 'placed' AND (running = 1 OR pending_since IS NOT NULL)`,
		h.ID, exceptApp).Scan(&mem)
	return hostLoad{h: h, reservedMem: mem.Int64}, err
}

// Confirm marca o ambiente como ligado no host (a reserva deixa de ser pendente).
func (p *Placer) Confirm(ctx context.Context, appID string) error {
	_, err := p.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET running = 1, pending_since = NULL, updated_at = ? WHERE app_id = ?`, p.Store.now(), appID)
	return err
}

// Stopped marca o ambiente como desligado (ou com o start falho): a reserva de memória some, a colocação fica.
func (p *Placer) Stopped(ctx context.Context, appID string) error {
	_, err := p.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET running = 0, pending_since = NULL, updated_at = ? WHERE app_id = ?`, p.Store.now(), appID)
	return err
}

// Forget apaga a colocação de um ambiente removido.
func (p *Placer) Forget(ctx context.Context, appID string) error {
	_, err := p.Store.DB.Write.ExecContext(ctx, `DELETE FROM host_placements WHERE app_id = ?`, appID)
	return err
}

// rulesTx lê as regras do tenant: hosts permitidos (allow) e, por host, os tenants de um host exclusivo.
func rulesTx(ctx context.Context, q queryer, tenantID string) (allow map[string]bool, exclusive map[string]map[string]bool, err error) {
	allow = map[string]bool{}
	exclusive = map[string]map[string]bool{}
	rows, err := q.QueryContext(ctx, `SELECT tenant_id, host_id, mode FROM host_tenant_rules`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t, h, mode string
		if err := rows.Scan(&t, &h, &mode); err != nil {
			return nil, nil, err
		}
		switch mode {
		case "allow":
			if t == tenantID {
				allow[h] = true
			}
		case "exclusive":
			if exclusive[h] == nil {
				exclusive[h] = map[string]bool{}
			}
			exclusive[h][t] = true
		}
	}
	return allow, exclusive, rows.Err()
}

// ServiceAdapter adapta o Placer à interface que o serviço de ambientes usa (workspaces.Placer).
type ServiceAdapter struct{ P *Placer }

// Place reserva o host do ambiente.
func (a ServiceAdapter) Place(ctx context.Context, tenantID, appID string, memBytes, diskBytes, cpuMillis int64, image string) error {
	_, err := a.P.Place(ctx, PlaceRequest{TenantID: tenantID, AppID: appID, MemBytes: memBytes, DiskBytes: diskBytes, CPUMillis: cpuMillis, Image: image})
	return err
}

// Forget apaga a colocação do ambiente.
func (a ServiceAdapter) Forget(ctx context.Context, appID string) error {
	return a.P.Forget(ctx, appID)
}

// Confirm marca o ambiente como ligado.
func (a ServiceAdapter) Confirm(ctx context.Context, appID string) error {
	return a.P.Confirm(ctx, appID)
}

// Stopped marca o ambiente como desligado.
func (a ServiceAdapter) Stopped(ctx context.Context, appID string) error {
	return a.P.Stopped(ctx, appID)
}
