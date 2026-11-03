package wshosts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/runtime/docker"
)

// reconcileTTL é por quanto a lista de ambientes de um host remoto é reaproveitada: containerAlive chama Reconcile por ambiente.
const reconcileTTL = 5 * time.Second

// Router despacha cada chamada de runtime ao host onde o ambiente vive. Implementa, de forma estrutural, as interfaces
// estreitas que os serviços já usam (workspaces.Runtime, provisioning.Runtime, imageupdate.Runtime, medição de disco,
// métricas e terminal): o resto do código não precisa saber que há mais de um host.
type Router struct {
	Store *Store
	Local HostRuntime
	// Dial cria o runtime de um host remoto (cliente do agente); o resultado é guardado enquanto o endereço e as credenciais não mudam.
	Dial func(h *Host) (HostRuntime, error)
	Log  *slog.Logger

	mu      sync.Mutex
	remotes map[string]cachedRuntime
	recon   map[string]reconEntry // lista de ambientes de cada host remoto, reaproveitada por poucos segundos
}

type reconEntry struct {
	at   time.Time
	list []docker.Running
}

type cachedRuntime struct {
	key string
	rt  HostRuntime
}

func (r *Router) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// HostOf devolve o host do ambiente: o da colocação ou, sem ela, o servidor local.
func (r *Router) HostOf(ctx context.Context, appID string) (*Host, error) {
	pl, err := r.Store.PlacementOf(ctx, appID)
	if errors.Is(err, sql.ErrNoRows) {
		if err := r.Store.EnsureLocal(ctx); err != nil {
			return nil, err
		}
		return r.Store.Get(ctx, LocalID)
	}
	if err != nil {
		return nil, err
	}
	h, err := r.Store.Get(ctx, pl.HostID)
	if err != nil {
		return nil, err
	}
	if pl.State == "lost" && h.State != StateLost {
		h.State = StateLost
	}
	return h, nil
}

// runtimeOf devolve o runtime de um host (local ou cliente do agente em cache).
func (r *Router) runtimeOf(h *Host) (HostRuntime, error) {
	if h.Kind == KindLocal {
		return r.Local, nil
	}
	sum := sha256.Sum256(append([]byte(h.Address+"\x00"), h.SecretEnc...))
	key := string(sum[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.remotes[h.ID]; ok && c.key == key {
		return c.rt, nil
	}
	if r.Dial == nil {
		return nil, &HostUnavailableError{HostID: h.ID, Err: errors.New("sem cliente para o host remoto")}
	}
	rt, err := r.Dial(h)
	if err != nil {
		return nil, &HostUnavailableError{HostID: h.ID, Err: err}
	}
	if r.remotes == nil {
		r.remotes = map[string]cachedRuntime{}
	}
	r.remotes[h.ID] = cachedRuntime{key: key, rt: rt}
	return rt, nil
}

// RuntimeOfHost devolve o runtime do host indicado, sem conferir o estado (saúde, reconciliação e movimentos).
func (r *Router) RuntimeOfHost(ctx context.Context, hostID string) (HostRuntime, error) {
	h, err := r.Store.Get(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return r.runtimeOf(h)
}

// HostError devolve o erro de host do ambiente (indisponível ou perdido) ou nil quando o host está bem: o serviço de ambientes
// o usa para mostrar o estado "indisponível", para não decidir TTL durante a queda e para não marcar erro ao desligar.
func (r *Router) HostError(ctx context.Context, appID string) error {
	h, err := r.HostOf(ctx, appID)
	if err != nil {
		return nil
	}
	switch {
	case h.State == StateLost:
		return &LostError{HostID: h.ID}
	case h.UnreachableSince != "":
		return &HostUnavailableError{HostID: h.ID}
	}
	return nil
}

// forApp devolve o runtime do host do ambiente. Host perdido e host indisponível recusam logo, sem esperar o prazo da rede.
func (r *Router) forApp(ctx context.Context, appID string) (HostRuntime, error) {
	h, err := r.HostOf(ctx, appID)
	if err != nil {
		return nil, err
	}
	if h.State == StateLost {
		return nil, &LostError{HostID: h.ID}
	}
	if h.UnreachableSince != "" {
		return nil, &HostUnavailableError{HostID: h.ID}
	}
	return r.runtimeOf(h)
}

// forAppAny é como forApp, mas tenta mesmo com o host marcado indisponível (desligar, sonda): o host pode ter voltado.
func (r *Router) forAppAny(ctx context.Context, appID string) (HostRuntime, error) {
	h, err := r.HostOf(ctx, appID)
	if err != nil {
		return nil, err
	}
	if h.State == StateLost {
		return nil, &LostError{HostID: h.ID}
	}
	return r.runtimeOf(h)
}

func (r *Router) Start(ctx context.Context, spec docker.StartSpec) (*docker.Started, error) {
	h, err := r.HostOf(ctx, spec.AppID)
	if err != nil {
		return nil, err
	}
	rt, err := r.forApp(ctx, spec.AppID)
	if err != nil {
		return nil, err
	}
	defer r.forgetRecon(h.ID)
	return rt.Start(ctx, spec)
}

func (r *Router) Stop(ctx context.Context, appID string) error {
	h, err := r.HostOf(ctx, appID)
	if err != nil {
		return err
	}
	rt, err := r.forAppAny(ctx, appID)
	if err != nil {
		return err
	}
	defer r.forgetRecon(h.ID)
	return rt.Stop(ctx, appID)
}

func (r *Router) ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return "", err
	}
	return rt.ExecOutput(ctx, appID, user, cmd, stdin)
}

func (r *Router) PrepareWorkdir(ctx context.Context, appID, name string) error {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.PrepareWorkdir(ctx, appID, name)
}

func (r *Router) Attach(ctx context.Context, appID string) error {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.Attach(ctx, appID)
}

func (r *Router) OpenTTY(ctx context.Context, appID string, cmd []string, cols, rows uint) (TTY, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	return rt.OpenTTY(ctx, appID, cmd, cols, rows)
}

func (r *Router) Stats(ctx context.Context, appID string) (*docker.Stats, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	return rt.Stats(ctx, appID)
}

func (r *Router) DiskUsage(ctx context.Context, appID string) (int64, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return 0, err
	}
	return rt.DiskUsage(ctx, appID)
}

// RemoveDataDir apaga a pasta do ambiente no host dele; num host perdido não há o que apagar (FR-023).
func (r *Router) RemoveDataDir(ctx context.Context, appID string) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	var lost *LostError
	if errors.As(err, &lost) {
		return nil
	}
	if err != nil {
		return err
	}
	return rt.RemoveDataDir(ctx, appID)
}

// deferred diz se a pasta e a imagem só serão preparadas no primeiro start (há host remoto ou o local está desativado):
// só então o host do ambiente ainda não é conhecido na criação do app (FR-006).
func (r *Router) deferred(ctx context.Context) bool {
	if remote, err := r.Store.HasRemote(ctx); err == nil && remote {
		return true
	}
	if err := r.Store.EnsureLocal(ctx); err != nil {
		return false
	}
	h, err := r.Store.Get(ctx, LocalID)
	return err == nil && h.State != StateAvailable
}

// EnsureDataDir cria a pasta de dados do ambiente no host dele; sem colocação e com a escolha adiada, não faz nada.
func (r *Router) EnsureDataDir(ctx context.Context, appID string) error {
	if _, err := r.Store.PlacementOf(ctx, appID); errors.Is(err, sql.ErrNoRows) && r.deferred(ctx) {
		return nil
	}
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.EnsureDataDir(ctx, appID)
}

// CheckImage confere a imagem na criação do app (o comportamento de hoje); com a escolha do host adiada, fica para o start.
func (r *Router) CheckImage(ctx context.Context, ref string) error {
	if r.deferred(ctx) {
		return nil
	}
	return r.Local.CheckImage(ctx, ref)
}

// Ping confere o servidor local (o mesmo teste de hoje; os hosts remotos têm a própria verificação de saúde).
func (r *Router) Ping(ctx context.Context) error { return r.Local.Ping(ctx) }

// RefreshImage atualiza a imagem no servidor local (erros dele valem) e, em seguida, nos hosts remotos alcançáveis (erros só no log).
func (r *Router) RefreshImage(ctx context.Context, ref string) (updated, present bool, err error) {
	updated, present, err = r.Local.RefreshImage(ctx, ref)
	hosts, herr := r.Store.List(ctx)
	if herr != nil {
		return updated, present, err
	}
	for _, h := range hosts {
		if h.Kind != KindRemote || h.State == StateLost || h.UnreachableSince != "" {
			continue
		}
		rt, rerr := r.runtimeOf(h)
		if rerr != nil {
			continue
		}
		if u, _, rerr := rt.RefreshImage(ctx, ref); rerr != nil {
			r.log().Warn("não foi possível atualizar a imagem no host", "host", h.ID, "err", rerr)
		} else if u {
			updated = true
		}
	}
	return updated, present, err
}

// Reconcile junta os ambientes de todos os hosts. O servidor local vale como hoje (erro dele é erro). Um host remoto que
// não responde NÃO desliga nada: os ambientes que ele tinha ligados continuam constando como ligados (FR-014).
func (r *Router) Reconcile(ctx context.Context) ([]docker.Running, error) {
	res, err := r.Local.Reconcile(ctx)
	if err != nil {
		return res, err
	}
	return r.addRemote(ctx, res), nil
}

// addRemote acrescenta os ambientes dos hosts remotos.
func (r *Router) addRemote(ctx context.Context, res []docker.Running) []docker.Running {
	hosts, err := r.Store.List(ctx)
	if err != nil {
		return res
	}
	for _, h := range hosts {
		if h.Kind != KindRemote || h.State == StateLost {
			continue
		}
		if h.UnreachableSince == "" {
			if list, ok := r.remoteList(ctx, h); ok {
				res = append(res, list...)
				continue
			}
		}
		res = append(res, r.assumeRunning(ctx, h.ID)...)
	}
	return res
}

func (r *Router) remoteList(ctx context.Context, h *Host) ([]docker.Running, bool) {
	r.mu.Lock()
	if e, ok := r.recon[h.ID]; ok && time.Since(e.at) < reconcileTTL {
		r.mu.Unlock()
		return e.list, true
	}
	r.mu.Unlock()
	rt, err := r.runtimeOf(h)
	if err != nil {
		return nil, false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := rt.Reconcile(cctx)
	if err != nil {
		r.log().Warn("não foi possível listar os ambientes do host", "host", h.ID, "err", err)
		return nil, false
	}
	r.mu.Lock()
	if r.recon == nil {
		r.recon = map[string]reconEntry{}
	}
	r.recon[h.ID] = reconEntry{at: time.Now(), list: list}
	r.mu.Unlock()
	return list, true
}

// assumeRunning devolve, como ligados, os ambientes que a colocação diz estar ligados no host que não respondeu.
func (r *Router) assumeRunning(ctx context.Context, hostID string) []docker.Running {
	rows, err := r.Store.DB.Read.QueryContext(ctx, `SELECT app_id FROM host_placements WHERE host_id = ? AND running = 1`, hostID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []docker.Running
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, docker.Running{AppID: id, Running: true})
		}
	}
	return out
}

// Transport devolve o transporte HTTP que alcança o editor e a prévia do ambiente pelo agente do host dele; nil para o
// servidor local (o proxy fala direto pela rede do ambiente).
func (r *Router) Transport(appID string) http.RoundTripper {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h, err := r.HostOf(ctx, appID)
	if err != nil || h.Kind == KindLocal || h.State == StateLost {
		return nil
	}
	rt, err := r.runtimeOf(h)
	if err != nil {
		return nil
	}
	return transportOf(rt, appID)
}

// forgetRecon descarta a lista guardada do host (depois de ligar ou desligar um ambiente nele).
func (r *Router) forgetRecon(hostID string) {
	r.mu.Lock()
	delete(r.recon, hostID)
	r.mu.Unlock()
}

// PortProber é implementado pelo runtime de um host remoto: a porta do ambiente aceita conexão, medido de dentro do host.
type PortProber interface {
	PortOpen(ctx context.Context, appID string, port int) bool
}

// PortOpen é a sonda de porta da prévia (workspaces.Service.Probe): addr é averitor-ws-{id}:{porta}. No servidor local, conecta
// direto; num host remoto, pergunta ao agente dele.
func (r *Router) PortOpen(ctx context.Context, addr string) bool {
	host, portStr, err := net.SplitHostPort(addr)
	if err == nil && strings.HasPrefix(host, docker.ContainerName("")) {
		appID := strings.TrimPrefix(host, docker.ContainerName(""))
		if port, perr := strconv.Atoi(portStr); perr == nil {
			if h, herr := r.HostOf(ctx, appID); herr == nil && h.Kind == KindRemote {
				if h.State == StateLost || h.UnreachableSince != "" {
					return false
				}
				if rt, rerr := r.runtimeOf(h); rerr == nil {
					if p, ok := rt.(PortProber); ok {
						return p.PortOpen(ctx, appID, port)
					}
				}
				return false
			}
		}
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// ---------- backups: sempre no host onde o ambiente vive ----------

// notMoving recusa mudar a pasta ou os backups de um ambiente enquanto ela é copiada para outro servidor: uma restauração ou
// uma remoção no meio da cópia deixaria o destino com dados rasgados ou órfãos.
func (r *Router) notMoving(ctx context.Context, appID string) error {
	if pl, err := r.Store.PlacementOf(ctx, appID); err == nil && pl.State == "moving" {
		return &MovingError{}
	}
	return nil
}

func (r *Router) BackupDataDir(ctx context.Context, appID, name string) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.BackupDataDir(ctx, appID, name)
}

func (r *Router) RestoreDataDir(ctx context.Context, appID, name string) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.RestoreDataDir(ctx, appID, name)
}

func (r *Router) ListBackups(ctx context.Context, appID string) ([]docker.BackupFile, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	return rt.ListBackups(ctx, appID)
}

func (r *Router) StatBackup(ctx context.Context, appID, name string) (docker.BackupFile, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return docker.BackupFile{}, err
	}
	return rt.StatBackup(ctx, appID, name)
}

func (r *Router) RemoveBackup(ctx context.Context, appID, name string) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.RemoveBackup(ctx, appID, name)
}

func (r *Router) OpenBackup(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	return rt.OpenBackup(ctx, appID, name)
}

func (r *Router) WriteBackup(ctx context.Context, appID, name string, rd io.Reader) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	if err != nil {
		return err
	}
	return rt.WriteBackup(ctx, appID, name, rd)
}

// RemoveAllBackups apaga os backups do app no host dele; num host perdido não há o que apagar (FR-023).
func (r *Router) RemoveAllBackups(ctx context.Context, appID string) error {
	if err := r.notMoving(ctx, appID); err != nil {
		return err
	}
	rt, err := r.forApp(ctx, appID)
	var lost *LostError
	if errors.As(err, &lost) {
		return nil
	}
	if err != nil {
		return err
	}
	return rt.RemoveAllBackups(ctx, appID)
}
