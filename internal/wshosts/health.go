package wshosts

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// Padrões da verificação de saúde (FR-013): 3 falhas de 30 s dão cerca de 105 s até "indisponível", dentro dos 2 minutos.
const (
	DefaultHealthInterval = 30 * time.Second
	DefaultFailThreshold  = 3
	DefaultWorkers        = 8
	probeTimeout          = 5 * time.Second
	maxBackoff            = 2 * time.Minute
	pendingStale          = 15 * time.Minute // uma reserva pendente mais velha que isto, sem contêiner, é órfã
)

// Health verifica a saúde de cada host e reconcilia o registro com o que existe de fato nele. O custo cresce de forma
// proporcional ao número de hosts: um pool pequeno, prazo curto por host e recuo nos que estão fora do ar.
type Health struct {
	Store   *Store
	Router  *Router
	Alert   AlertFunc
	Log     *slog.Logger
	Now     func() time.Time
	Workers int // padrão 8
	// Interval é o intervalo entre verificações (só usado para o recuo); FailThreshold, o número de falhas seguidas até "indisponível".
	Interval      time.Duration
	FailThreshold int
	// OnRecovered (opcional) roda quando um host volta a responder (a reconciliação é feita por Reconcile).
	OnRecovered func(ctx context.Context, h *Host)

	mu      sync.Mutex
	reconAt map[string]time.Time
}

func (h *Health) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Health) log() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}

func (h *Health) threshold() int {
	if h.FailThreshold > 0 {
		return h.FailThreshold
	}
	return DefaultFailThreshold
}

func (h *Health) interval() time.Duration {
	if h.Interval > 0 {
		return h.Interval
	}
	return DefaultHealthInterval
}

func (h *Health) alert(ctx context.Context, kind, sev, key string, params map[string]any) {
	if h.Alert != nil {
		h.Alert(ctx, kind, sev, key, params)
	}
}

// backoff é a espera entre tentativas num host já marcado indisponível: dobra a cada falha, até 2 minutos. Antes de o host ser
// marcado indisponível a espera é a normal (30 s), para a queda ser notada a tempo.
func (h *Health) backoff(host *Host) time.Duration {
	if host.UnreachableSince == "" {
		return 0
	}
	extra := host.FailCount - h.threshold()
	d := h.interval()
	for i := 0; i < extra && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

// Run é a tarefa do agendador: verifica todos os hosts (o local também, para manter a capacidade atualizada).
func (h *Health) Run(ctx context.Context) error {
	if err := h.Store.EnsureLocal(ctx); err != nil {
		return err
	}
	hosts, err := h.Store.List(ctx)
	if err != nil {
		return err
	}
	workers := h.Workers
	if workers <= 0 {
		workers = DefaultWorkers
	}
	jobs := make(chan *Host)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for host := range jobs {
				h.checkHost(ctx, host)
			}
		}()
	}
	for _, host := range hosts {
		if host.State == StateLost {
			continue
		}
		if host.Kind == KindRemote && host.CheckedAt != "" && host.UnreachableSince != "" {
			if t, err := time.Parse(time.RFC3339, host.CheckedAt); err == nil && h.now().Sub(t) < h.backoff(host) {
				continue // recuo: ainda não é hora de tentar de novo
			}
		}
		jobs <- host
	}
	close(jobs)
	wg.Wait()
	return nil
}

func (h *Health) checkHost(ctx context.Context, host *Host) {
	cctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if host.Kind == KindLocal {
		h.checkLocal(cctx, host)
		return
	}
	rt, err := h.Router.runtimeOf(host)
	if err != nil {
		h.failed(ctx, host, err)
		return
	}
	var info StatusInfo
	if p, ok := rt.(AgentProber); ok {
		st, err := p.StatusFull(cctx)
		if err != nil {
			h.failed(ctx, host, err)
			return
		}
		if !st.DockerOK {
			h.failed(ctx, host, fmt.Errorf("o Docker do host não responde"))
			return
		}
		info = statusInfoOf(st)
	} else {
		st, err := rt.Status(cctx)
		if err != nil || st == nil {
			h.failed(ctx, host, err)
			return
		}
		info = StatusInfo{APIVersion: APIVersion, DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch, MemTotal: st.MemTotal,
			MemAvailable: st.MemAvailable, DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent, ImageRef: st.ImageRef, ImageDigest: st.ImageDigest}
	}
	wasDown := host.UnreachableSince != ""
	if err := h.Store.RecordStatus(ctx, host.ID, info); err != nil {
		h.log().Warn("não foi possível gravar a verificação do host", "host", host.ID, "err", err)
		return
	}
	fresh, err := h.Store.Get(ctx, host.ID)
	if err != nil {
		return
	}
	_ = h.Store.RecordSample(ctx, fresh)
	if fresh.Incompatible() {
		h.alert(ctx, "host_incompatible", "high", "alert.host_incompatible", map[string]any{"host": fresh.Name, "found": fresh.APIVersion, "expected": APIVersion})
	}
	h.limits(ctx, fresh)
	if wasDown {
		h.log().Info("host voltou a responder", "host", host.ID)
		if h.OnRecovered != nil {
			h.OnRecovered(ctx, fresh)
		}
	}
}

func statusInfoOf(st *agentwire.Status) StatusInfo {
	return StatusInfo{
		AgentVersion: st.AgentVersion, APIVersion: st.APIVersion, DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch,
		MemTotal: st.MemTotal, MemAvailable: st.MemAvailable, DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent,
		ImageRef: st.ImageRef, ImageDigest: st.ImageDigest,
	}
}

// checkLocal mantém a capacidade do servidor local atualizada; falha nele não o marca indisponível (o Docker local fora do ar
// já é o erro de hoje).
func (h *Health) checkLocal(ctx context.Context, host *Host) {
	st, err := h.Router.Local.Status(ctx)
	if err != nil || st == nil {
		return
	}
	if err := h.Store.RecordStatus(ctx, host.ID, StatusInfo{AgentVersion: "local", APIVersion: APIVersion, DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch,
		MemTotal: st.MemTotal, MemAvailable: st.MemAvailable, DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent, ImageRef: st.ImageRef, ImageDigest: st.ImageDigest}); err != nil {
		return
	}
	if fresh, err := h.Store.Get(ctx, host.ID); err == nil {
		_ = h.Store.RecordSample(ctx, fresh)
		h.limits(ctx, fresh)
	}
}

func (h *Health) failed(ctx context.Context, host *Host, cause error) {
	reason := "sem resposta"
	if cause != nil {
		reason = safeReason(cause)
	}
	became, err := h.Store.RecordFailure(ctx, host.ID, reason, h.threshold())
	if err != nil {
		h.log().Warn("não foi possível gravar a falha do host", "host", host.ID, "err", err)
		return
	}
	if became {
		h.log().Warn("host indisponível", "host", host.ID, "reason", reason)
		h.alert(ctx, "host_unavailable", "high", "alert.host_unavailable", map[string]any{"host": host.Name})
	}
}

// limits alerta quando o host chegou ao limite de segurança por reserva ou por uso real; nunca desliga nada (FR-007a, FR-018).
func (h *Health) limits(ctx context.Context, host *Host) {
	if host.State == StateLost || host.MemTotal == 0 {
		return
	}
	var reserved int64
	_ = h.Store.DB.Read.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(mem_bytes), 0) FROM host_placements WHERE host_id = ? AND state = 'placed' AND (running = 1 OR pending_since IS NOT NULL)`, host.ID).Scan(&reserved)
	reason := ""
	switch {
	case host.MemTotal-host.MemAvailable >= memCap(host):
		reason = "uso real de memória"
	case baseMem(host)+reserved >= memCap(host):
		reason = "memória reservada"
	case host.DiskTotal > 0 && usedDisk(host) >= diskCap(host):
		reason = "uso real de disco"
	}
	if reason != "" {
		name := host.Name
		h.alert(ctx, "host_capacity", "high", "alert.host_capacity", map[string]any{"host": name, "reason": reason})
	}
	// proteção do servidor (spec 006): o uso real de memória ou de disco passou do limite de segurança; só a central é avisada
	if resource := Protecting(host); resource != "" {
		h.alert(ctx, "server_capacity", "high", "alert.server_capacity", map[string]any{"host": host.Name, "resource": resource})
	}
}

// Protecting diz se o uso real do servidor passou do limite de segurança ("memory" ou "disk"); vazio se está dentro dele.
func Protecting(h *Host) string {
	switch {
	case h.State == StateLost || h.MemTotal == 0:
		return ""
	case h.MemTotal-h.MemAvailable >= memCap(h):
		return "memory"
	case h.DiskTotal > 0 && usedDisk(h) >= diskCap(h):
		return "disk"
	}
	return ""
}

// ---------- reconciliação ----------

// Reconcile compara o que existe em cada host com o registro (FR-015). Roda ao subir, a cada intervalo e quando um host volta.
// Só corrige o registro de colocações (ligado ou não, reservas pendentes órfãs) e avisa no log do que for estranho: nunca
// desliga, recria nem apaga ambiente. Não roda para host indisponível ou perdido.
func (h *Health) Reconcile(ctx context.Context, force bool, every time.Duration) error {
	hosts, err := h.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, host := range hosts {
		if host.Kind != KindRemote || host.State == StateLost || host.UnreachableSince != "" {
			continue
		}
		if !force && !h.due(host.ID, every) {
			continue
		}
		h.ReconcileHost(ctx, host)
	}
	return nil
}

// ReconcileHost reconcilia um host (já alcançável).
func (h *Health) ReconcileHost(ctx context.Context, host *Host) {
	rt, err := h.Router.runtimeOf(host)
	if err != nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	list, err := rt.Reconcile(cctx)
	cancel()
	if err != nil {
		h.log().Warn("não foi possível listar os ambientes do host", "host", host.ID, "err", err)
		return
	}
	h.reconcileHost(ctx, host, list)
}

func (h *Health) due(hostID string, every time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.reconAt == nil {
		h.reconAt = map[string]time.Time{}
	}
	if t, ok := h.reconAt[hostID]; ok && h.now().Sub(t) < every {
		return false
	}
	h.reconAt[hostID] = h.now()
	return true
}

func (h *Health) reconcileHost(ctx context.Context, host *Host, list []docker.Running) {
	alive := map[string]bool{}
	for _, r := range list {
		alive[r.AppID] = r.Running
	}
	rows, err := h.Store.DB.Read.QueryContext(ctx, `SELECT app_id, running, COALESCE(pending_since, '') FROM host_placements WHERE host_id = ? AND state = 'placed'`, host.ID)
	if err != nil {
		return
	}
	type row struct {
		app     string
		running bool
		pending string
	}
	var placed []row
	for rows.Next() {
		var r row
		var run int
		if rows.Scan(&r.app, &run, &r.pending) == nil {
			r.running = run == 1
			placed = append(placed, r)
		}
	}
	rows.Close()
	known := map[string]bool{}
	for _, p := range placed {
		known[p.app] = true
		up := alive[p.app]
		switch {
		case p.running && !up:
			h.setRunning(ctx, p.app, false)
		case !p.running && up && p.pending == "":
			h.setRunning(ctx, p.app, true)
		case p.pending != "" && !up:
			if t, err := time.Parse(time.RFC3339, p.pending); err == nil && h.now().Sub(t) > pendingStale {
				h.setRunning(ctx, p.app, false) // reserva órfã: o start nunca terminou
			}
		}
	}
	for id := range alive {
		if !known[id] {
			h.log().Warn("o host tem um ambiente que o registro não conhece; nada foi alterado", "host", host.ID, "app", id)
		}
	}
}

func (h *Health) setRunning(ctx context.Context, appID string, running bool) {
	v := 0
	if running {
		v = 1
	}
	_, _ = h.Store.DB.Write.ExecContext(ctx, `UPDATE host_placements SET running = ?, pending_since = NULL, updated_at = ? WHERE app_id = ?`, v, h.Store.now(), appID)
}

// BackfillApp é um ambiente que já existia antes dos hosts: a colocação dele (no servidor local) é criada com os limites efetivos
// de hoje, para a reserva do servidor local incluir o que já roda (FR-004).
type BackfillApp struct {
	TenantID  string
	AppID     string
	MemBytes  int64
	DiskBytes int64
	CPUMillis int64
	Running   bool
}

// Backfill grava as colocações que faltam, sem alterar as existentes, exceto a CPU reservada: uma colocação anterior à spec 006
// (cpu_millis = 0) recebe a CPU efetiva do app.
func (s *Store) Backfill(ctx context.Context, apps []BackfillApp) error {
	if len(apps) == 0 {
		return nil
	}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	for _, a := range apps {
		run := 0
		if a.Running {
			run = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO host_placements (tenant_id, app_id, host_id, mem_bytes, disk_bytes, cpu_millis, running, state, placed_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, 'placed', ?, ?)`,
			a.TenantID, a.AppID, LocalID, a.MemBytes, a.DiskBytes, a.CPUMillis, run, now, now); err != nil {
			return err
		}
		if a.CPUMillis > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE host_placements SET cpu_millis = ? WHERE app_id = ? AND cpu_millis = 0`, a.CPUMillis, a.AppID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
