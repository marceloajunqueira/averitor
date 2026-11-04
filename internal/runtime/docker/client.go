// Package docker isola o Docker Engine: rede, contêiner e diretório de cada ambiente.
// O contêiner e a rede existem só com o ambiente ligado; os dados ficam em /data/workspaces/{appId}.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// EditorPort é a porta do code-server dentro do contêiner.
const EditorPort = 13337

// Rótulos usados na reconciliação após reiniciar o servidor.
const (
	LabelApp   = "averitor.app"
	LabelOrg   = "averitor.org"
	LabelImage = "averitor.image"
)

var idPattern = regexp.MustCompile(`^[a-z0-9]{8,64}$`)

// ErrBadID indica um id de app que poderia escapar do diretório de dados.
var ErrBadID = errors.New("id de app inválido")

// Config reúne o que o cliente precisa saber da instalação.
type Config struct {
	Host        string // ex.: unix:///var/run/docker.sock ou tcp://docker-socket-proxy:2375
	DataDir     string // /data visto pelo Averitor
	HostPath    string // o mesmo /data visto pelo Docker do host (usado nos bind mounts)
	HelperImage string // imagem do contêiner auxiliar (a do workspace)
	UID         int    // uid/gid do usuário do workspace
	// AIProxy liga o Averitor às redes dos ambientes também com o apelido AIProxyAlias, que é onde o proxy de IA responde.
	AIProxy bool
}

// AIProxyAlias é o nome do Averitor dentro da rede de cada ambiente, para o proxy de IA (http://averitor-ai:8090/v1).
const AIProxyAlias = "averitor-ai"

// Client fala com o Docker Engine.
type Client struct {
	cli    *client.Client
	cfg    Config
	selfID string
	cpu    cpuMeter // uso de CPU da máquina entre duas chamadas de Status
}

// New cria o cliente; o id do próprio Averitor (hostname do contêiner) é usado para conectá-lo às redes dos ambientes.
func New(cfg Config) (*Client, error) {
	if cfg.UID < 1 {
		cfg.UID = 1000
	}
	if cfg.HostPath == "" {
		cfg.HostPath = cfg.DataDir
	}
	var opts []client.Opt
	if cfg.Host != "" {
		opts = append(opts, client.WithHost(cfg.Host))
	}
	cli, err := client.New(opts...)
	if err != nil {
		return nil, err
	}
	self, _ := os.Hostname()
	return &Client{cli: cli, cfg: cfg, selfID: self}, nil
}

func (c *Client) Close() error { return c.cli.Close() }

// hostPathFromMounts acha, entre as montagens do contêiner do Averitor, onde dataDir está no host.
func hostPathFromMounts(mounts []container.MountPoint, dataDir string) (string, bool) {
	best := ""
	for _, m := range mounts {
		dst := strings.TrimRight(m.Destination, "/")
		switch {
		case dst == strings.TrimRight(dataDir, "/"):
			return m.Source, true
		case strings.HasPrefix(dataDir, dst+"/") && len(dst) > len(best):
			best = dst
		}
	}
	if best == "" {
		return "", false
	}
	for _, m := range mounts {
		if strings.TrimRight(m.Destination, "/") == best {
			return filepath.Join(m.Source, strings.TrimPrefix(dataDir, best)), true
		}
	}
	return "", false
}

// DetectHostPath descobre, pelo contêiner do próprio Averitor, onde o diretório de dados está no host (pasta ou
// volume nomeado). Fora de um contêiner mantém o caminho configurado, que então é o mesmo do host.
func (c *Client) DetectHostPath(ctx context.Context) (string, error) {
	res, err := c.cli.ContainerInspect(ctx, c.selfID, client.ContainerInspectOptions{})
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return c.cfg.HostPath, nil
		}
		return "", err
	}
	if p, ok := hostPathFromMounts(res.Container.Mounts, c.cfg.DataDir); ok {
		c.cfg.HostPath = p
	}
	return c.cfg.HostPath, nil
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.cli.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	return err
}

// ContainerName e NetworkName seguem o contrato de runtime.
func ContainerName(appID string) string { return "averitor-ws-" + appID }
func NetworkName(appID string) string   { return "averitor-net-" + appID }

// Addr é o endereço do editor visto pelo Averitor (DNS da rede do ambiente).
func Addr(appID string) string { return fmt.Sprintf("%s:%d", ContainerName(appID), EditorPort) }

// LocalDir e HostDir devolvem o diretório do app visto pelo Averitor e pelo Docker do host.
func (c *Client) LocalDir(appID string) string {
	return filepath.Join(c.cfg.DataDir, "workspaces", appID)
}
func (c *Client) HostDir(appID string) string {
	return filepath.Join(c.cfg.HostPath, "workspaces", appID)
}

// LocalRunDir e HostRunDir são a pasta temporária de arquivos entregues ao ambiente (AGENTS.md, configuração
// do Zoo Code, chave de implantação). Fica em /data/run/{appId}, com permissão 0700 do Averitor, e é apagada ao parar.
func (c *Client) LocalRunDir(appID string) string { return filepath.Join(c.cfg.DataDir, "run", appID) }
func (c *Client) HostRunDir(appID string) string  { return filepath.Join(c.cfg.HostPath, "run", appID) }

func checkID(appID string) error {
	if !idPattern.MatchString(appID) {
		return ErrBadID
	}
	return nil
}

// ---------- diretório do app (contêiner auxiliar de vida curta) ----------

// EnsureDataDir cria /data/workspaces/{appId}/home com o dono do workspace.
// O Averitor cria as pastas (roda sem privilégios) e um contêiner auxiliar só com CAP_CHOWN ajusta o dono.
func (c *Client) EnsureDataDir(ctx context.Context, appID string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	home := filepath.Join(c.LocalDir(appID), "home")
	if ownedByWorkspace(home, c.cfg.UID) {
		return nil // já preparada (o primeiro start de um app existente chama de novo): não refaz o chown -R
	}
	err := os.MkdirAll(home, 0o755)
	if errors.Is(err, os.ErrPermission) {
		// /data/workspaces pode ter sido criada como root pelo Docker (origem de uma montagem do auxiliar): devolve-a ao Averitor
		self := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
		if herr := c.runHelper(ctx, []string{"chown", self, "/w"}, []string{"CHOWN"}); herr != nil {
			return c.reachable(ctx, herr)
		}
		err = os.MkdirAll(home, 0o755)
	}
	if err != nil {
		return err
	}
	owner := fmt.Sprintf("%d:%d", c.cfg.UID, c.cfg.UID)
	return c.reachable(ctx, c.runHelper(ctx, []string{"chown", "-R", owner, "/w/" + appID}, []string{"CHOWN"}))
}

// EnsureCacheDir cria /data/cache/{kind}/{key} (cache de pacotes compartilhado pelos ambientes de uma mesma área) e devolve
// o caminho no host para a montagem. A pasta é de escrita livre: o usuário do ambiente é outro uid, e o Averitor roda sem privilégios.
func (c *Client) EnsureCacheDir(kind, key string) (string, error) {
	if !kindPattern.MatchString(kind) || !idPattern.MatchString(key) {
		return "", ErrBadID
	}
	local := filepath.Join(c.cfg.DataDir, "cache", kind, key)
	if err := os.MkdirAll(local, 0o777); err != nil {
		return "", err
	}
	if err := os.Chmod(local, 0o777); err != nil {
		return "", err
	}
	return filepath.Join(c.cfg.HostPath, "cache", kind, key), nil
}

var kindPattern = regexp.MustCompile(`^[a-z]{2,16}$`)

var workdirRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// PrepareWorkdir garante que /home/averitor/{name} existe e é do usuário do ambiente antes de ligá-lo. Sem isso o Docker
// cria essa pasta como root (ela é o ponto de montagem do AGENTS.md) e o editor não consegue criar o .git dentro dela.
func (c *Client) PrepareWorkdir(ctx context.Context, appID, name string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if !workdirRe.MatchString(name) {
		return fmt.Errorf("nome de app inválido: %q", name)
	}
	if ownedByWorkspace(filepath.Join(c.LocalDir(appID), "home", name), c.cfg.UID) {
		return nil
	}
	script := `mkdir -p "/w/$1/home/$2" && chown "$3:$3" "/w/$1/home" "/w/$1/home/$2"`
	return c.reachable(ctx, c.runHelper(ctx, []string{"sh", "-c", script, "_", appID, name, strconv.Itoa(c.cfg.UID)}, []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}))
}

// ownedByWorkspace diz se a pasta existe e pertence ao usuário do ambiente (caminho rápido: sem contêiner auxiliar).
func ownedByWorkspace(dir string, uid int) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == uid
}

// RemoveDataDir apaga o diretório do app; os arquivos pertencem ao uid do workspace, então quem apaga é o auxiliar.
func (c *Client) RemoveDataDir(ctx context.Context, appID string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if err := c.runHelper(ctx, []string{"rm", "-rf", "/w/" + appID}, []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}); err != nil {
		return err
	}
	_ = os.Remove(c.LocalDir(appID))
	return nil
}

func (c *Client) runHelper(ctx context.Context, cmd []string, caps []string) error {
	return c.runHelperWith(ctx, helperRun{cmd: cmd, caps: caps})
}

// helperRun descreve um contêiner auxiliar: o comando, as capacidades, montagens além de workspaces em /w e o prazo.
type helperRun struct {
	cmd     []string
	caps    []string
	binds   []string
	timeout time.Duration
	// name e labels (opcionais) identificam o auxiliar para a limpeza de órfãos (backup de apps publicados, spec 007).
	name   string
	labels map[string]string
}

func (c *Client) runHelperWith(ctx context.Context, h helperRun) error {
	cmd, caps := h.cmd, h.caps
	if h.timeout <= 0 {
		h.timeout = 5 * time.Minute
	}
	if c.cfg.HelperImage == "" {
		return errors.New("imagem do contêiner auxiliar não configurada")
	}
	// O Docker cria como root a pasta de origem de uma montagem que não existe; criada aqui, ela fica com o dono do Averitor.
	if err := os.MkdirAll(filepath.Join(c.cfg.DataDir, "workspaces"), 0o755); err != nil {
		return err
	}
	if err := c.ensureImage(ctx, c.cfg.HelperImage); err != nil {
		return err
	}
	labels := map[string]string{"averitor.helper": "1"}
	for k, v := range h.labels {
		labels[k] = v
	}
	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:   h.name,
		Config: &container.Config{Image: c.cfg.HelperImage, Entrypoint: cmd[:1], Cmd: cmd[1:], User: "0", NetworkDisabled: true, Labels: labels},
		HostConfig: &container.HostConfig{
			Binds:          append([]string{filepath.Join(c.cfg.HostPath, "workspaces") + ":/w"}, h.binds...),
			CapDrop:        []string{"ALL"},
			CapAdd:         caps,
			ReadonlyRootfs: true,
			SecurityOpt:    []string{"no-new-privileges"},
		},
	})
	if err != nil {
		return err
	}
	defer func() {
		_, _ = c.cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, client.ContainerRemoveOptions{Force: true})
	}()
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	wait := c.cli.ContainerWait(waitCtx, resp.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case err := <-wait.Error:
		return err
	case st := <-wait.Result:
		if st.StatusCode != 0 {
			return fmt.Errorf("contêiner auxiliar terminou com código %d", st.StatusCode)
		}
	}
	return nil
}

// pulls agrupa os downloads simultâneos da mesma imagem: dez criações de app juntas baixam a imagem uma vez só.
var pulls = struct {
	sync.Mutex
	inflight map[string]*pull
}{inflight: map[string]*pull{}}

type pull struct {
	done chan struct{}
	err  error
}

func (c *Client) ensureImage(ctx context.Context, ref string) error {
	if _, err := c.cli.ImageInspect(ctx, ref); err == nil {
		return nil
	}
	pulls.Lock()
	p, running := pulls.inflight[ref]
	if !running {
		p = &pull{done: make(chan struct{})}
		pulls.inflight[ref] = p
	}
	pulls.Unlock()
	if running {
		select {
		case <-p.done:
			return p.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p.err = c.pullImage(ctx, ref)
	pulls.Lock()
	delete(pulls.inflight, ref)
	pulls.Unlock()
	close(p.done)
	return p.err
}

func (c *Client) pullImage(ctx context.Context, ref string) error {
	rc, err := c.cli.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("imagem %s indisponível: %w", ref, err)
	}
	defer rc.Close()
	_, err = io.Copy(io.Discard, rc)
	return err
}

// RefreshImage baixa a versão mais recente de ref quando a imagem já existe no servidor (imagem sem uso não é baixada).
// updated diz se o conteúdo mudou; ambientes já ligados só a usam quando forem ligados de novo.
func (c *Client) RefreshImage(ctx context.Context, ref string) (updated, present bool, err error) {
	before, err := c.cli.ImageInspect(ctx, ref)
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return false, false, nil
		}
		return false, false, c.reachable(ctx, err)
	}
	if err := c.pullImage(ctx, ref); err != nil {
		return false, true, c.reachable(ctx, err)
	}
	after, err := c.cli.ImageInspect(ctx, ref)
	if err != nil {
		return false, true, c.reachable(ctx, err)
	}
	return after.ID != before.ID, true, nil
}

// ---------- ambiente ligado ----------

// StartSpec descreve o ambiente a ligar.
type StartSpec struct {
	AppID    string
	OrgID    string
	Image    string
	Env      []string
	Files    []File     // arquivos entregues ao ambiente, somente leitura (AGENTS.md, configuração do Zoo Code, chaves)
	Caches   []CacheRef // pastas de cache do host, com escrita (cache do npm da área)
	MemoryB  int64
	NanoCPUs int64
	Cmd      []string
}

// Started devolve o que o Averitor precisa guardar e usar no proxy.
type Started struct {
	ContainerID string
	Network     string
	Addr        string
}

// Start cria a rede e o contêiner do ambiente, inicia-o e conecta o Averitor à rede. É idempotente.
func (c *Client) Start(ctx context.Context, spec StartSpec) (started *Started, err error) {
	if err := checkID(spec.AppID); err != nil {
		return nil, err
	}
	mounts, err := c.writeRunFiles(spec.AppID, spec.Files)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			c.removeRunFiles(spec.AppID) // um start que falhou não deixa a chave de IA nem a de implantação no disco
		}
	}()
	if err := c.ensureImage(ctx, spec.Image); err != nil {
		return nil, err
	}
	netName := NetworkName(spec.AppID)
	if err := c.ensureNetwork(ctx, netName, spec.AppID, spec.OrgID); err != nil {
		return nil, err
	}

	name := ContainerName(spec.AppID)
	if existing, err := c.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{}); err == nil {
		if existing.Container.State != nil && existing.Container.State.Running {
			c.connectSelf(ctx, netName)
			return &Started{ContainerID: existing.Container.ID, Network: netName, Addr: Addr(spec.AppID)}, nil
		}
		_, _ = c.cli.ContainerRemove(ctx, existing.Container.ID, client.ContainerRemoveOptions{Force: true})
	}

	init := true
	// sem swap (memória + swap = memória) e com teto de processos: um ambiente descontrolado não pode travar o servidor todo
	var swap int64
	if spec.MemoryB > 0 {
		swap = spec.MemoryB
	}
	pids := int64(1024)
	env := append([]string(nil), spec.Env...)
	binds := []string{filepath.Join(c.HostDir(spec.AppID), "home") + ":/home/averitor"}
	for _, m := range mounts {
		binds = append(binds, m.HostPath+":"+m.ContainerPath+":ro")
	}
	for _, ref := range spec.Caches {
		host, err := c.EnsureCacheDir(ref.Kind, ref.Key)
		if err != nil {
			slog.Warn("não foi possível preparar o cache do ambiente", "kind", ref.Kind, "err", err)
			continue
		}
		binds = append(binds, host+":"+ref.ContainerPath)
		if ref.EnvVar != "" {
			env = append(env, ref.EnvVar+"="+ref.ContainerPath)
		}
	}
	labels := map[string]string{LabelApp: spec.AppID, LabelOrg: spec.OrgID, LabelImage: spec.Image}
	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{Image: spec.Image, Env: env, Labels: labels, Cmd: spec.Cmd},
		HostConfig: &container.HostConfig{
			Binds:     binds,
			Resources: container.Resources{Memory: spec.MemoryB, MemorySwap: swap, NanoCPUs: spec.NanoCPUs, PidsLimit: &pids},
			// O usuário do ambiente pode virar root dentro dele (sudo) para a IA instalar pacotes com apt. Por isso não há
			// no-new-privileges, e só voltam as capacidades de que sudo, apt e dpkg precisam; o resto continua descartado.
			// O ambiente segue isolado: rede própria por app, sem socket do Docker, sem --privileged, sem acesso ao host.
			CapDrop: []string{"ALL"},
			CapAdd:  []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "SETUID", "SETGID", "SYS_CHROOT", "KILL", "AUDIT_WRITE"},
			Init:    &init, // recolhe os processos do pip que terminam em segundo plano
		},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{netName: {}}},
		Name:             name,
	})
	if err != nil {
		return nil, err
	}
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		_, _ = c.cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, client.ContainerRemoveOptions{Force: true})
		return nil, err
	}
	if err := c.settle(ctx, resp.ID); err != nil {
		_, _ = c.cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, client.ContainerRemoveOptions{Force: true})
		return nil, err
	}
	c.connectSelf(ctx, netName)
	return &Started{ContainerID: resp.ID, Network: netName, Addr: Addr(spec.AppID)}, nil
}

// StartError indica que o ambiente iniciou e encerrou logo em seguida; Log é o fim da saída dele.
type StartError struct {
	ExitCode int
	Log      string
}

func (e *StartError) Error() string {
	return fmt.Sprintf("o ambiente encerrou logo ao iniciar (código %d): %s", e.ExitCode, e.Log)
}

// startGrace é quanto o Averitor espera para ver se o ambiente se mantém de pé antes de dá-lo como ligado.
const startGrace = 2 * time.Second

// settle confere que o contêiner continua em execução e, se ele já saiu, devolve o código e o fim do log.
func (c *Client) settle(ctx context.Context, id string) error {
	select {
	case <-time.After(startGrace):
	case <-ctx.Done():
		return ctx.Err()
	}
	in, err := c.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil || in.Container.State == nil || in.Container.State.Running {
		return nil
	}
	return &StartError{ExitCode: in.Container.State.ExitCode, Log: c.logTail(ctx, id, 30)}
}

// exited explica por que o contêiner não está rodando: devolve StartError com o código de saída e o fim do log; se não
// conseguir, devolve o erro original.
func (c *Client) exited(ctx context.Context, name string, orig error) error {
	in, err := c.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil || in.Container.State == nil || in.Container.State.Running {
		return orig
	}
	return &StartError{ExitCode: in.Container.State.ExitCode, Log: c.logTail(ctx, in.Container.ID, 30)}
}

// logTail devolve as últimas linhas da saída do contêiner, numa só linha por registro.
func (c *Client) logTail(ctx context.Context, id string, n int) string {
	rc, err := c.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: fmt.Sprint(n)})
	if err != nil {
		return ""
	}
	defer rc.Close()
	var out, errb bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &errb, io.LimitReader(rc, 64<<10)); err != nil {
		return strings.TrimSpace(out.String() + errb.String())
	}
	return strings.Join(strings.Fields(out.String()+"\n"+errb.String()), " ")
}

func (c *Client) ensureNetwork(ctx context.Context, name, appID, orgID string) error {
	if _, err := c.cli.NetworkInspect(ctx, name, client.NetworkInspectOptions{}); err == nil {
		return nil
	}
	_, err := c.cli.NetworkCreate(ctx, name, client.NetworkCreateOptions{
		Driver: "bridge",
		Labels: map[string]string{LabelApp: appID, LabelOrg: orgID},
	})
	return err
}

// connectSelf liga o Averitor à rede do ambiente para alcançar o editor pelo DNS do Docker.
func (c *Client) connectSelf(ctx context.Context, netName string) {
	if c.selfID == "" {
		return
	}
	ep := &network.EndpointSettings{}
	if c.cfg.AIProxy {
		ep.Aliases = []string{AIProxyAlias}
	}
	_, _ = c.cli.NetworkConnect(ctx, netName, client.NetworkConnectOptions{Container: c.selfID, EndpointConfig: ep})
}

// Stop desconecta o Averitor, remove o contêiner e a rede; o diretório do app permanece. É idempotente.
func (c *Client) Stop(ctx context.Context, appID string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	netName := NetworkName(appID)
	if c.selfID != "" {
		_, _ = c.cli.NetworkDisconnect(ctx, netName, client.NetworkDisconnectOptions{Container: c.selfID, Force: true})
	}
	if _, err := c.cli.ContainerRemove(ctx, ContainerName(appID), client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	if _, err := c.cli.NetworkRemove(ctx, netName, client.NetworkRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	c.removeRunFiles(appID)
	return nil
}

// ---------- exec e estatísticas ----------

// ExecOutput roda um comando não interativo no ambiente (ex.: gravar a identidade do commit) e devolve stdout.
func (c *Client) ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error) {
	if err := checkID(appID); err != nil {
		return "", err
	}
	created, err := c.cli.ExecCreate(ctx, ContainerName(appID), client.ExecCreateOptions{
		User: user, Cmd: cmd, AttachStdout: true, AttachStderr: true, AttachStdin: len(stdin) > 0,
	})
	if err != nil {
		if strings.Contains(err.Error(), "is not running") {
			return "", c.exited(ctx, ContainerName(appID), err)
		}
		return "", err
	}
	att, err := c.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return "", err
	}
	defer att.Close()
	if len(stdin) > 0 {
		_, _ = att.Conn.Write(stdin)
		_ = att.CloseWrite()
	}
	var out, errb bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &errb, att.Reader); err != nil {
		return "", err
	}
	insp, err := c.cli.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return "", err
	}
	if insp.ExitCode != 0 {
		return out.String(), fmt.Errorf("comando terminou com código %d: %s", insp.ExitCode, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Stats é o consumo instantâneo de um ambiente.
type Stats struct {
	MemBytes uint64
	CPUNanos uint64 // uso acumulado de CPU; o coletor calcula a diferença entre amostras
}

func (c *Client) Stats(ctx context.Context, appID string) (*Stats, error) {
	if err := checkID(appID); err != nil {
		return nil, err
	}
	return c.statsOf(ctx, ContainerName(appID))
}

// statsOf lê o consumo de um contêiner pelo nome ou id.
func (c *Client) statsOf(ctx context.Context, nameOrID string) (*Stats, error) {
	resp, err := c.cli.ContainerStats(ctx, nameOrID, client.ContainerStatsOptions{Stream: false})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var raw struct {
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
		CPUStats struct {
			CPUUsage struct {
				Total uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
		} `json:"cpu_stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	mem := raw.MemoryStats.Usage
	// cgroup v2 usa inactive_file; v1, total_inactive_file. Sem tirar o cache de arquivos a memória sai inflada.
	for _, key := range []string{"inactive_file", "total_inactive_file"} {
		if cache, ok := raw.MemoryStats.Stats[key]; ok {
			if cache < mem {
				mem -= cache
			}
			break
		}
	}
	return &Stats{MemBytes: mem, CPUNanos: raw.CPUStats.CPUUsage.Total}, nil
}

// ---------- reconciliação ----------
