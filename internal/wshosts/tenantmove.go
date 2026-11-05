package wshosts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// Estados da movimentação de um tenant (tenant_moves.state).
const (
	TMQueued    = "queued"
	TMStopping  = "stopping"
	TMCopying   = "copying"
	TMAwaiting  = "awaiting_cleanup"
	TMDone      = "done"
	TMFailed    = "failed"
	TMCanceled  = "canceled"
	AppPending  = "pending"
	AppCopying  = "copying"
	AppCopied   = "copied"
	AppSwitched = "switched"
	AppFailed   = "failed"
	AppCanceled = "canceled"
)

// TenantMoveEnv são as partes da movimentação que dependem do resto do Averitor.
type TenantMoveEnv interface {
	// StopTenantEnvs pede o desligamento ordenado dos ambientes ligados do tenant (cancela a fila dele e salva o trabalho).
	StopTenantEnvs(ctx context.Context, tenantID string) error
	// AppName devolve o nome do app para a tela (vazio se não achar).
	AppName(ctx context.Context, tenantID, appID string) string
}

// copyKindChecker é implementado pelo runtime de um host que sabe dizer se copia a pasta de backups (agente com copy-kind).
type copyKindChecker interface {
	SupportsCopyKind(ctx context.Context) (bool, error)
}

// HostRef identifica um servidor na tela da central.
type HostRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MisplacedApp é um app cujo ambiente está fora do servidor do tenant (colocação mista).
type MisplacedApp struct {
	AppID    string `json:"appId"`
	AppName  string `json:"appName"`
	HostID   string `json:"hostId"`
	HostName string `json:"hostName,omitempty"`
}

// MovePreview é o resumo mostrado antes de confirmar a movimentação.
type MovePreview struct {
	From           HostRef        `json:"from"`
	To             HostRef        `json:"to"`
	Apps           int            `json:"apps"`
	Running        int            `json:"running"`
	DataBytes      int64          `json:"dataBytes"`
	BackupBytes    int64          `json:"backupBytes"`
	NeedBytes      int64          `json:"needBytes"`
	DestFreeBytes  int64          `json:"destFreeBytes"`
	DestAfterBytes int64          `json:"destAfterBytes"`
	Misplaced      []MisplacedApp `json:"misplaced"`
	Position       int            `json:"position"`
	OK             bool           `json:"ok"`
	Reason         string         `json:"reason"`
}

// TenantMoveApp é o andamento de um app dentro da movimentação.
type TenantMoveApp struct {
	AppID   string `json:"appId"`
	AppName string `json:"appName"`
	From    string `json:"from"`
	State   string `json:"state"`
	Bytes   int64  `json:"bytes"`
}

// TenantMove é uma movimentação de tenant como a tela a mostra.
type TenantMove struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenantId"`
	From        string          `json:"from"`
	To          string          `json:"to"`
	State       string          `json:"state"`
	Position    int             `json:"position,omitempty"`
	AppsTotal   int             `json:"appsTotal"`
	AppsDone    int             `json:"appsDone"`
	BytesTotal  int64           `json:"bytesTotal"`
	BytesCopied int64           `json:"bytesCopied"`
	Apps        []TenantMoveApp `json:"apps"`
	Error       string          `json:"error"`
	QueuedAt    string          `json:"queuedAt"`
	StartedAt   string          `json:"startedAt,omitempty"`
	FinishedAt  string          `json:"finishedAt,omitempty"`
}

// Active diz se a movimentação mantém o tenant em manutenção.
func (m *TenantMove) Active() bool {
	return m.State == TMQueued || m.State == TMStopping || m.State == TMCopying
}

// TenantMoveService move o tenant inteiro entre servidores: uma de cada vez em toda a central, com os ambientes desligados, dados e
// backups copiados e conferidos, e a troca de servidor numa única transação só quando tudo conferiu. A origem nunca é alterada
// antes da troca, e só é limpa depois da confirmação.
type TenantMoveService struct {
	Store  *Store
	Router *Router
	Env    TenantMoveEnv
	// Audit (opcional) registra o fim de uma movimentação feita pelo worker (tenant.move.done|fail).
	Audit func(ctx context.Context, action, tenantID string, details map[string]any)
	// Moves limpa as cópias antigas (as linhas host_moves criadas na troca).
	Moves *MoveService
	Log   *slog.Logger
	Now   func() time.Time
	// StopTimeout é quanto esperar que os ambientes desliguem; StallTimeout, quanto uma cópia pode ficar sem progresso; PollEvery, o intervalo
	// das conferências. Padrões: 10 min, 10 min e 2 s.
	StopTimeout  time.Duration
	StallTimeout time.Duration
	PollEvery    time.Duration

	mu      sync.Mutex
	wake    chan struct{}
	cancels map[string]context.CancelCauseFunc // por tenant
	// busy é verdadeiro do instante em que o worker pega uma movimentação até ela terminar; cancelReq guarda o pedido de cancelamento
	// que chegou antes de o cancelamento do contexto ser registrado.
	busy      bool
	cancelReq map[string]bool
}

var errStalled = errors.New("travada")

func (s *TenantMoveService) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *TenantMoveService) stopTimeout() time.Duration {
	if s.StopTimeout > 0 {
		return s.StopTimeout
	}
	return 10 * time.Minute
}

func (s *TenantMoveService) stallTimeout() time.Duration {
	if s.StallTimeout > 0 {
		return s.StallTimeout
	}
	return 10 * time.Minute
}

func (s *TenantMoveService) poll() time.Duration {
	if s.PollEvery > 0 {
		return s.PollEvery
	}
	return 2 * time.Second
}

func (s *TenantMoveService) now() string {
	if s.Now != nil {
		return s.Now().UTC().Format(time.RFC3339Nano)
	}
	return s.Store.now()
}

func (s *TenantMoveService) wakeCh() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
	return s.wake
}

func (s *TenantMoveService) poke() {
	select {
	case s.wakeCh() <- struct{}{}:
	default:
	}
}

type tmPlacement struct {
	AppID   string
	HostID  string
	Running bool
	State   string
}

// tenantHostID devolve o servidor do tenant (nulo = local) e o estado dele.
func (s *TenantMoveService) tenantRow(ctx context.Context, tenantID string) (host, state string, err error) {
	var h sql.NullString
	err = s.Store.DB.Read.QueryRowContext(ctx, `SELECT host_id, state FROM tenants WHERE id = ?`, tenantID).Scan(&h, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	host = LocalID
	if h.Valid && h.String != "" {
		host = h.String
	}
	return host, state, nil
}

func (s *TenantMoveService) placements(ctx context.Context, tenantID string) ([]tmPlacement, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT app_id, host_id, running OR pending_since IS NOT NULL, state FROM host_placements WHERE tenant_id = ? ORDER BY app_id`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tmPlacement
	for rows.Next() {
		var p tmPlacement
		var run int
		if err := rows.Scan(&p.AppID, &p.HostID, &run, &p.State); err != nil {
			return nil, err
		}
		p.Running = run == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *TenantMoveService) hostRef(ctx context.Context, id string) HostRef {
	if h, err := s.Store.Get(ctx, id); err == nil {
		name := h.Name
		return HostRef{ID: h.ID, Name: name}
	}
	return HostRef{ID: id}
}

// Preview calcula o resumo da movimentação sem alterar nada. Uma recusa vem em OK=false com o motivo (disk, same_host, dest_state, source_state,
// active_move, tenant_state, agent_outdated); só um erro de leitura ou de servidor fora do ar é devolvido como erro.
func (s *TenantMoveService) Preview(ctx context.Context, tenantID, toHost string) (*MovePreview, error) {
	from, state, err := s.tenantRow(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	pv := &MovePreview{From: s.hostRef(ctx, from), To: s.hostRef(ctx, toHost), Misplaced: []MisplacedApp{}}
	refuse := func(reason string) (*MovePreview, error) {
		pv.OK, pv.Reason = false, reason
		return pv, nil
	}
	to, err := s.Store.Get(ctx, toHost)
	if err != nil {
		return nil, err
	}
	pv.To = HostRef{ID: to.ID, Name: to.Name}
	if state != "active" && state != "suspended" {
		return refuse("tenant_state")
	}
	var open int
	if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE tenant_id = ? AND state IN ('queued', 'stopping', 'copying', 'awaiting_cleanup')`, tenantID).Scan(&open); err != nil {
		return nil, err
	}
	if open > 0 {
		return refuse("active_move")
	}
	if to.ID == from {
		return refuse("same_host")
	}
	if !eligible(to) {
		return refuse("dest_state")
	}
	pls, err := s.placements(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{to.ID: true}
	check := func(h *Host) (bool, error) {
		if seen[h.ID] && h.ID != to.ID {
			return true, nil
		}
		seen[h.ID] = true
		rt, err := s.Router.runtimeOf(h)
		if err != nil {
			return false, err
		}
		if fc, ok := rt.(copyKindChecker); ok {
			return fc.SupportsCopyKind(ctx)
		}
		return true, nil
	}
	if ok, err := check(to); err != nil {
		return nil, err
	} else if !ok {
		return refuse("agent_outdated")
	}
	toSeen := map[string]bool{}
	for _, p := range pls {
		if p.HostID == to.ID {
			continue
		}
		src, err := s.Store.Get(ctx, p.HostID)
		if err != nil {
			return nil, err
		}
		if src.State == StateLost || src.UnreachableSince != "" || p.State == "lost" {
			return refuse("source_state")
		}
		if archMismatch(src, to) {
			return refuse("arch_mismatch")
		}
		if !toSeen[src.ID] {
			toSeen[src.ID] = true
			if ok, err := check(src); err != nil {
				return nil, err
			} else if !ok {
				return refuse("agent_outdated")
			}
		}
		rt, err := s.Router.runtimeOf(src)
		if err != nil {
			return nil, err
		}
		data, err := rt.DiskUsage(ctx, p.AppID)
		if err != nil && !isNotExist(err) {
			return nil, err
		}
		backups, err := rt.ListBackups(ctx, p.AppID)
		if err != nil && !isNotExist(err) {
			return nil, err
		}
		var bk int64
		for _, b := range backups {
			bk += b.Size
		}
		pv.Apps++
		pv.DataBytes += data
		pv.BackupBytes += bk
		if p.Running {
			pv.Running++
		}
		if p.HostID != from {
			name := ""
			if s.Env != nil {
				name = s.Env.AppName(ctx, tenantID, p.AppID)
			}
			pv.Misplaced = append(pv.Misplaced, MisplacedApp{AppID: p.AppID, AppName: name, HostID: p.HostID, HostName: s.hostRef(ctx, p.HostID).Name})
		}
	}
	pv.NeedBytes = pv.DataBytes + pv.BackupBytes
	var queued, active int64
	if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes_total), 0), COUNT(1) FROM tenant_moves WHERE to_host = ? AND state IN ('queued', 'stopping', 'copying')`, to.ID).Scan(&queued, &active); err != nil {
		return nil, err
	}
	var ahead int
	if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE state IN ('queued', 'stopping', 'copying')`).Scan(&ahead); err != nil {
		return nil, err
	}
	pv.Position = ahead + 1
	if to.DiskTotal > 0 {
		pv.DestFreeBytes = diskCap(to) - usedDisk(to) - queued
		if pv.DestFreeBytes < 0 {
			pv.DestFreeBytes = 0
		}
	}
	pv.DestAfterBytes = pv.DestFreeBytes - pv.NeedBytes
	if to.DiskTotal == 0 || pv.NeedBytes > pv.DestFreeBytes {
		return refuse("disk")
	}
	pv.OK = true
	return pv, nil
}

func isNotExist(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist)
}

// Start valida de novo (sem confiar na prévia) e enfileira a movimentação.
func (s *TenantMoveService) Start(ctx context.Context, actor, tenantID, toHost string) (*TenantMove, error) {
	pv, err := s.Preview(ctx, tenantID, toHost)
	if err != nil {
		return nil, err
	}
	if !pv.OK {
		return nil, &MoveRefusedError{Reason: pv.Reason}
	}
	pls, err := s.placements(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	summary, _ := json.Marshal(pv)
	id, now := db.NewID(), s.now()
	tx, err := s.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	from, _, _ := s.tenantRow(ctx, tenantID)
	var total int
	for _, p := range pls {
		if p.HostID != toHost {
			total++
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tenant_moves (id, tenant_id, from_host, to_host, state, apps_total, bytes_total, summary, actor_id, queued_at) VALUES (?, ?, ?, ?, 'queued', ?, ?, ?, ?, ?)`,
		id, tenantID, from, toHost, total, pv.NeedBytes, string(summary), actor, now); err != nil {
		if isUnique(err) {
			return nil, &MoveRefusedError{Reason: "active_move"}
		}
		return nil, err
	}
	for _, p := range pls {
		if p.HostID == toHost {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tenant_move_apps (move_id, app_id, from_host, state) VALUES (?, ?, ?, 'pending')`, id, p.AppID, p.HostID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.poke()
	return s.Get(ctx, id)
}

const tmCols = `id, tenant_id, from_host, to_host, state, apps_total, apps_done, bytes_total, bytes_copied, error, queued_at, COALESCE(started_at, ''), COALESCE(finished_at, '')`

func scanTenantMove(r interface{ Scan(...any) error }) (*TenantMove, error) {
	var m TenantMove
	if err := r.Scan(&m.ID, &m.TenantID, &m.From, &m.To, &m.State, &m.AppsTotal, &m.AppsDone, &m.BytesTotal, &m.BytesCopied, &m.Error, &m.QueuedAt, &m.StartedAt, &m.FinishedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

// Get devolve uma movimentação com os apps e, se estiver na fila, a posição.
func (s *TenantMoveService) Get(ctx context.Context, id string) (*TenantMove, error) {
	m, err := scanTenantMove(s.Store.DB.Read.QueryRowContext(ctx, `SELECT `+tmCols+` FROM tenant_moves WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMoveNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.fill(ctx, m)
}

// Latest devolve a movimentação ativa do tenant ou, sem ela, a última.
func (s *TenantMoveService) Latest(ctx context.Context, tenantID string) (*TenantMove, error) {
	m, err := scanTenantMove(s.Store.DB.Read.QueryRowContext(ctx, `SELECT `+tmCols+` FROM tenant_moves WHERE tenant_id = ?
	  ORDER BY (state IN ('queued', 'stopping', 'copying')) DESC, queued_at DESC, rowid DESC LIMIT 1`, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMoveNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.fill(ctx, m)
}

// History devolve as últimas movimentações do tenant, da mais recente para a mais antiga.
func (s *TenantMoveService) History(ctx context.Context, tenantID string, n int) ([]TenantMove, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT `+tmCols+` FROM tenant_moves WHERE tenant_id = ? ORDER BY queued_at DESC, rowid DESC LIMIT ?`, tenantID, n)
	if err != nil {
		return nil, err
	}
	var list []*TenantMove
	for rows.Next() {
		m, err := scanTenantMove(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		list = append(list, m)
	}
	_ = rows.Close()
	out := make([]TenantMove, 0, len(list))
	for _, m := range list {
		f, err := s.fill(ctx, m)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, nil
}

func (s *TenantMoveService) audit(ctx context.Context, action, tenantID string, details map[string]any) {
	if s.Audit != nil {
		s.Audit(ctx, action, tenantID, details)
	}
}

// List devolve as movimentações ativas e na fila de toda a central, na ordem de execução.
func (s *TenantMoveService) List(ctx context.Context) ([]TenantMove, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT `+tmCols+` FROM tenant_moves WHERE state IN ('queued', 'stopping', 'copying') ORDER BY (state = 'queued'), queued_at, rowid`)
	if err != nil {
		return nil, err
	}
	var list []*TenantMove
	for rows.Next() {
		m, err := scanTenantMove(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		list = append(list, m)
	}
	_ = rows.Close()
	out := make([]TenantMove, 0, len(list))
	for _, m := range list {
		f, err := s.fill(ctx, m)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, nil
}

func (s *TenantMoveService) fill(ctx context.Context, m *TenantMove) (*TenantMove, error) {
	rows, err := s.Store.DB.Read.QueryContext(ctx, `SELECT app_id, from_host, state, data_bytes + backup_bytes FROM tenant_move_apps WHERE move_id = ? ORDER BY app_id`, m.ID)
	if err != nil {
		return nil, err
	}
	m.Apps = []TenantMoveApp{}
	for rows.Next() {
		var a TenantMoveApp
		if err := rows.Scan(&a.AppID, &a.From, &a.State, &a.Bytes); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m.Apps = append(m.Apps, a)
	}
	_ = rows.Close()
	sort.Slice(m.Apps, func(i, j int) bool { return m.Apps[i].AppID < m.Apps[j].AppID })
	for i := range m.Apps {
		if s.Env != nil {
			m.Apps[i].AppName = s.Env.AppName(ctx, m.TenantID, m.Apps[i].AppID)
		}
	}
	if m.State == TMQueued {
		var pos int
		if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE (state IN ('stopping', 'copying')) OR (state = 'queued' AND (queued_at < ? OR (queued_at = ? AND rowid < (SELECT rowid FROM tenant_moves WHERE id = ?))))`, m.QueuedAt, m.QueuedAt, m.ID).Scan(&pos); err != nil {
			return nil, err
		}
		m.Position = pos + 1
	}
	return m, nil
}

// Misplaced lista os apps do tenant cujo ambiente está fora do servidor do tenant.
func (s *TenantMoveService) Misplaced(ctx context.Context, tenantID string) ([]MisplacedApp, error) {
	host, _, err := s.tenantRow(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	pls, err := s.placements(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := []MisplacedApp{}
	for _, p := range pls {
		if p.HostID != host {
			name := ""
			if s.Env != nil {
				name = s.Env.AppName(ctx, tenantID, p.AppID)
			}
			out = append(out, MisplacedApp{AppID: p.AppID, AppName: name, HostID: p.HostID, HostName: s.hostRef(ctx, p.HostID).Name})
		}
	}
	return out, nil
}
