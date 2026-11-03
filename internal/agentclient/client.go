package agentclient

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/averitor/averitor/internal/agent"
	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

// ErrOriginForbidden indica que o agente recusou a origem da central (AGENT_ALLOW_CIDR): erro de configuração, distinto do token.
var ErrOriginForbidden = agentwire.ErrOriginForbidden

// ErrBadCredentials indica que o agente recusou o token: é erro de configuração do host, não indisponibilidade.
var ErrBadCredentials = errors.New("o host recusou as credenciais (token inválido)")

// Prazos por tipo de chamada.
const (
	callTimeout   = 30 * time.Second
	execTimeout   = 5 * time.Minute
	imageTimeout  = 20 * time.Minute
	backupTimeout = 50 * time.Minute
	startTimeout  = 10 * time.Minute
)

// Client fala com o agente de um host remoto por HTTPS com o token do host e implementa wshosts.HostRuntime.
type Client struct {
	base   *url.URL
	token  string
	hc     *http.Client
	hostID string
}

var (
	_ wshosts.HostRuntime = (*Client)(nil)
	_ wshosts.Transporter = (*Client)(nil)
)

// New cria o cliente. address é a URL HTTPS do agente (o domínio do host); http:// só é aceito para testes locais.
func New(hostID, address, token string, rt http.RoundTripper) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("endereço do agente inválido")
	}
	if token == "" {
		return nil, errors.New("token do host ausente")
	}
	if rt == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConnsPerHost = 2
		t.IdleConnTimeout = 60 * time.Second
		rt = t
	}
	return &Client{base: u, token: token, hostID: hostID, hc: &http.Client{Transport: rt}}, nil
}

func (c *Client) unavailable(err error) error {
	return &wshosts.HostUnavailableError{HostID: c.hostID, Err: scrub(err)}
}

// scrub troca o erro de rede por uma causa curta, sem endereço nem credencial (a mensagem é mostrada ao super admin e vai para o log).
func scrub(err error) error {
	var dns *net.DNSError
	var cert x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("tempo esgotado")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &dns):
		return errors.New("o domínio do host não resolve")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("conexão recusada")
	case errors.As(err, &cert), errors.As(err, &unknown), errors.As(err, &host):
		return errors.New("certificado do host inválido")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("tempo esgotado")
	}
	return errors.New("falha de rede")
}

func (c *Client) url(path string, q url.Values) string {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	if q != nil {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// do faz a chamada e traduz o corpo de erro nos tipos que o resto do código já trata.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, q url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path, q), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || resp.StatusCode == http.StatusNoContent {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			return nil
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out); err != nil {
			return c.unavailable(fmt.Errorf("resposta inválida do agente"))
		}
		return nil
	}
	return c.errorOf(resp)
}

func (c *Client) errorOf(resp *http.Response) error {
	var eb agentwire.ErrorBody
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &eb)
	switch {
	case resp.StatusCode == http.StatusForbidden && eb.Code == agentwire.CodeOriginForbidden:
		return ErrOriginForbidden
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrBadCredentials
	case eb.Code == agentwire.CodeStartFailed:
		return &docker.StartError{ExitCode: eb.ExitCode, Log: eb.Log}
	case eb.Code == agentwire.CodeDockerUnavailable:
		return &docker.UnavailableError{Err: errors.New("o Docker do host não responde")}
	case eb.Code == agentwire.CodeNotFound:
		return os.ErrNotExist
	case eb.Code == agentwire.CodeImageUnavailable:
		return errors.New(eb.Message)
	case eb.Code == "" && (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout):
		return c.unavailable(fmt.Errorf("o agente não respondeu (HTTP %d)", resp.StatusCode)) // o proxy reverso do host sem o agente atrás
	case eb.Message != "":
		return errors.New(eb.Message)
	default:
		return fmt.Errorf("o agente respondeu HTTP %d", resp.StatusCode)
	}
}

// StatusFull devolve o status completo do agente (versão, Docker, capacidade, imagem).
func (c *Client) StatusFull(ctx context.Context) (*agentwire.Status, error) {
	var st agentwire.Status
	if err := c.do(ctx, 25*time.Second, http.MethodGet, "/v1/status", nil, nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SupportsCopyKind diz se o agente copia também a pasta de backups (feature copy-kind); um agente antigo só copia os dados e a
// movimentação do tenant inteiro não pode começar com ele.
func (c *Client) SupportsCopyKind(ctx context.Context) (bool, error) {
	st, err := c.StatusFull(ctx)
	if err != nil {
		return false, err
	}
	for _, f := range st.Features {
		if f == agentwire.FeatureCopyKind {
			return true, nil
		}
	}
	return false, nil
}

// Ping confere que o agente responde e que o Docker dele está de pé.
func (c *Client) Ping(ctx context.Context) error {
	st, err := c.StatusFull(ctx)
	if err != nil {
		return err
	}
	if !st.DockerOK {
		return &docker.UnavailableError{Err: errors.New("o Docker do host não responde")}
	}
	return nil
}

func (c *Client) Status(ctx context.Context) (*docker.Status, error) {
	st, err := c.StatusFull(ctx)
	if err != nil {
		return nil, err
	}
	return &docker.Status{
		DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch, MemTotal: st.MemTotal, MemAvailable: st.MemAvailable,
		DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent, ImageRef: st.ImageRef, ImageDigest: st.ImageDigest,
	}, nil
}

func appPath(appID, suffix string) string { return "/v1/apps/" + url.PathEscape(appID) + suffix }

func (c *Client) Start(ctx context.Context, spec docker.StartSpec) (*docker.Started, error) {
	in := agentwire.StartRequest{OrgID: spec.OrgID, Image: spec.Image, Env: spec.Env, MemoryB: spec.MemoryB, NanoCPUs: spec.NanoCPUs, Cmd: spec.Cmd}
	for _, f := range spec.Files {
		in.Files = append(in.Files, agentwire.File{Name: f.Name, Data: f.Data, Mode: uint32(f.Mode), ContainerPath: f.ContainerPath})
	}
	for _, ch := range spec.Caches {
		in.Caches = append(in.Caches, agentwire.Cache{Kind: ch.Kind, Key: ch.Key, ContainerPath: ch.ContainerPath, EnvVar: ch.EnvVar})
	}
	var out agentwire.Started
	if err := c.do(ctx, startTimeout, http.MethodPost, appPath(spec.AppID, "/start"), nil, in, &out); err != nil {
		return nil, err
	}
	return &docker.Started{ContainerID: out.ContainerID, Network: out.Network, Addr: out.Addr}, nil
}

func (c *Client) Stop(ctx context.Context, appID string) error {
	return c.do(ctx, 2*time.Minute, http.MethodPost, appPath(appID, "/stop"), nil, nil, nil)
}

func (c *Client) Attach(ctx context.Context, appID string) error {
	return c.do(ctx, callTimeout, http.MethodPost, appPath(appID, "/attach"), nil, nil, nil)
}

func (c *Client) Reconcile(ctx context.Context) ([]docker.Running, error) {
	var list []agentwire.Container
	if err := c.do(ctx, callTimeout, http.MethodGet, "/v1/containers", nil, nil, &list); err != nil {
		return nil, err
	}
	out := make([]docker.Running, 0, len(list))
	for _, ct := range list {
		out = append(out, docker.Running{AppID: ct.AppID, ContainerID: ct.ContainerID, Running: ct.Running})
	}
	return out, nil
}

func (c *Client) EnsureDataDir(ctx context.Context, appID string) error {
	return c.do(ctx, 5*time.Minute, http.MethodPost, appPath(appID, "/ensure"), nil, nil, nil)
}

func (c *Client) PrepareWorkdir(ctx context.Context, appID, name string) error {
	return c.do(ctx, 5*time.Minute, http.MethodPost, appPath(appID, "/prepare"), nil, agentwire.NameBody{Name: name}, nil)
}

func (c *Client) RemoveDataDir(ctx context.Context, appID string) error {
	return c.do(ctx, 10*time.Minute, http.MethodDelete, appPath(appID, "/data"), nil, nil, nil)
}

func (c *Client) ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error) {
	var out agentwire.ExecResponse
	if err := c.do(ctx, execTimeout, http.MethodPost, appPath(appID, "/exec"), nil, agentwire.ExecRequest{User: user, Cmd: cmd, Stdin: stdin}, &out); err != nil {
		return "", err
	}
	if out.Error != "" {
		return out.Output, errors.New(out.Error)
	}
	return out.Output, nil
}

func (c *Client) Stats(ctx context.Context, appID string) (*docker.Stats, error) {
	var out agentwire.StatsResponse
	if err := c.do(ctx, callTimeout, http.MethodGet, appPath(appID, "/stats"), nil, nil, &out); err != nil {
		return nil, err
	}
	return &docker.Stats{MemBytes: out.MemBytes, CPUNanos: out.CPUNanos}, nil
}

func (c *Client) DiskUsage(ctx context.Context, appID string) (int64, error) {
	var out agentwire.DiskResponse
	if err := c.do(ctx, 3*time.Minute, http.MethodGet, appPath(appID, "/disk"), nil, nil, &out); err != nil {
		return 0, err
	}
	return out.Bytes, nil
}

func (c *Client) CheckImage(ctx context.Context, ref string) error {
	return c.do(ctx, imageTimeout, http.MethodPost, "/v1/images/check", nil, agentwire.ImageRequest{Ref: ref}, nil)
}

func (c *Client) RefreshImage(ctx context.Context, ref string) (updated, present bool, err error) {
	var out agentwire.ImageResponse
	if err := c.do(ctx, imageTimeout, http.MethodPost, "/v1/images/refresh", nil, agentwire.ImageRequest{Ref: ref}, &out); err != nil {
		return false, false, err
	}
	return out.Updated, out.Present, nil
}

func (c *Client) BackupDataDir(ctx context.Context, appID, name string) error {
	return c.do(ctx, backupTimeout, http.MethodPost, appPath(appID, "/backups"), nil, agentwire.NameBody{Name: name}, nil)
}

func (c *Client) RestoreDataDir(ctx context.Context, appID, name string) error {
	return c.do(ctx, backupTimeout, http.MethodPost, appPath(appID, "/backups/"+url.PathEscape(name)+"/restore"), nil, nil, nil)
}

func (c *Client) ListBackups(ctx context.Context, appID string) ([]docker.BackupFile, error) {
	var list []agentwire.Backup
	if err := c.do(ctx, callTimeout, http.MethodGet, appPath(appID, "/backups"), nil, nil, &list); err != nil {
		return nil, err
	}
	out := make([]docker.BackupFile, 0, len(list))
	for _, b := range list {
		out = append(out, docker.BackupFile{Name: b.Name, Size: b.Size, ModTime: b.ModTime})
	}
	return out, nil
}

func (c *Client) StatBackup(ctx context.Context, appID, name string) (docker.BackupFile, error) {
	var b agentwire.Backup
	if err := c.do(ctx, callTimeout, http.MethodGet, appPath(appID, "/backups/"+url.PathEscape(name)), nil, nil, &b); err != nil {
		return docker.BackupFile{}, err
	}
	return docker.BackupFile{Name: b.Name, Size: b.Size, ModTime: b.ModTime}, nil
}

func (c *Client) RemoveBackup(ctx context.Context, appID, name string) error {
	return c.do(ctx, callTimeout, http.MethodDelete, appPath(appID, "/backups/"+url.PathEscape(name)), nil, nil, nil)
}

// OpenBackup devolve o fluxo do arquivo do backup; quem chama fecha o corpo. O prazo vale para a conexão inteira (backupTimeout).
func (c *Client) OpenBackup(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(appPath(appID, "/backups/"+url.PathEscape(name)+"/content"), nil), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.hc.Do(req)
	if err != nil {
		cancel()
		return nil, c.unavailable(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer resp.Body.Close()
		return nil, c.errorOf(resp)
	}
	return &cancelBody{ReadCloser: resp.Body, cancel: cancel}, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// WriteBackup envia o arquivo do backup ao host, que o grava na pasta de backups do app.
func (c *Client) WriteBackup(ctx context.Context, appID, name string, r io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.url(appPath(appID, "/backups/"+url.PathEscape(name)+"/content"), nil), io.NopCloser(r))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/gzip")
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return c.errorOf(resp)
	}
	return nil
}

func (c *Client) RemoveAllBackups(ctx context.Context, appID string) error {
	return c.do(ctx, 5*time.Minute, http.MethodDelete, appPath(appID, "/backups"), nil, nil, nil)
}

// ---------- copiar a pasta do ambiente (mover entre hosts) ----------

var _ wshosts.Mover = (*Client)(nil)

// ExportData lê da origem o fluxo tar da pasta do ambiente e o escreve em w; um fluxo cortado no meio é erro.
func (c *Client) ExportData(ctx context.Context, appID string, kind docker.Kind, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(appPath(appID, "/export"), kindQuery(kind)), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.errorOf(resp)
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		return c.unavailable(err)
	}
	return nil
}

// ImportData envia o fluxo tar de r ao destino, que o extrai numa pasta de preparo; devolve o que foi extraído.
func (c *Client) ImportData(ctx context.Context, appID string, kind docker.Kind, r io.Reader) (*docker.Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.url(appPath(appID, "/import"), kindQuery(kind)), io.NopCloser(r))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, c.unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.errorOf(resp)
	}
	var m agentwire.Manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, c.unavailable(fmt.Errorf("resposta inválida do agente"))
	}
	return &docker.Manifest{Files: m.Files, Bytes: m.Bytes}, nil
}

// kindQuery acrescenta ?kind= (só quando não é o padrão, para falar com agentes antigos sem mudar nada).
func kindQuery(kind docker.Kind) url.Values {
	if kind == "" || kind == docker.KindData {
		return nil
	}
	return url.Values{agentwire.QueryKind: {string(kind)}}
}

// CommitImport troca a pasta de preparo pela pasta do ambiente.
func (c *Client) CommitImport(ctx context.Context, appID string, kind docker.Kind) error {
	return c.do(ctx, 15*time.Minute, http.MethodPost, appPath(appID, "/import/commit"), kindQuery(kind), nil, nil)
}

// DiscardImport apaga a pasta de preparo.
func (c *Client) DiscardImport(ctx context.Context, appID string, kind docker.Kind) error {
	return c.do(ctx, 5*time.Minute, http.MethodDelete, appPath(appID, "/import"), kindQuery(kind), nil, nil)
}

// ---------- editor, prévia e terminal ----------

// Transport devolve o transporte que leva as requisições do proxy do editor e da prévia (http://averitor-ws-{id}:{porta}/…)
// ao proxy reverso do agente, com o token e o Host original (o editor compara Origin com Host).
func (c *Client) Transport(appID string) http.RoundTripper {
	return &webTransport{c: c, appID: appID}
}

type webTransport struct {
	c     *Client
	appID string
}

func (t *webTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	port := req.URL.Port()
	if port == "" {
		port = "80"
	}
	out := req.Clone(req.Context())
	out.URL = &url.URL{Scheme: t.c.base.Scheme, Host: t.c.base.Host, Path: strings.TrimRight(t.c.base.Path, "/") + appPath(t.appID, "/web/"+port+req.URL.Path), RawQuery: req.URL.RawQuery}
	out.Host = ""
	out.Header = req.Header.Clone()
	out.Header.Set(agentwire.HeaderToken, t.c.token)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	out.Header.Set(agent.HeaderHost, host)
	resp, err := t.c.hc.Transport.RoundTrip(out)
	if err != nil {
		return nil, t.c.unavailable(err)
	}
	return resp, nil
}

// PortOpen diz se a porta do ambiente aceita conexão (a sonda da prévia), medida de dentro do host.
func (c *Client) PortOpen(ctx context.Context, appID string, port int) bool {
	return c.do(ctx, 3*time.Second, http.MethodGet, appPath(appID, "/portopen/"+fmt.Sprint(port)), nil, nil, nil) == nil
}

// OpenTTY abre o terminal do ambiente por WebSocket até o agente.
func (c *Client) OpenTTY(ctx context.Context, appID string, cmd []string, cols, rows uint) (wshosts.TTY, error) {
	u := *c.base
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + appPath(appID, "/tty")
	u.RawQuery = url.Values{"cols": {fmt.Sprint(cols)}, "rows": {fmt.Sprint(rows)}}.Encode()
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	if t, ok := c.hc.Transport.(*http.Transport); ok {
		d.TLSClientConfig = t.TLSClientConfig
	}
	conn, resp, err := d.DialContext(ctx, u.String(), http.Header{"Authorization": {"Bearer " + c.token}})
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			return nil, c.errorOf(resp)
		}
		return nil, c.unavailable(err)
	}
	return &wsTTY{conn: conn}, nil
}

type wsTTY struct {
	conn *websocket.Conn
	r    io.Reader
}

func (t *wsTTY) Read(p []byte) (int, error) {
	for {
		if t.r == nil {
			typ, r, err := t.conn.NextReader()
			if err != nil {
				return 0, io.EOF
			}
			if typ != websocket.BinaryMessage {
				continue
			}
			t.r = r
		}
		n, err := t.r.Read(p)
		if errors.Is(err, io.EOF) {
			t.r = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (t *wsTTY) Write(p []byte) (int, error) {
	if err := t.conn.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *wsTTY) Resize(_ context.Context, cols, rows uint) error {
	b, _ := json.Marshal(agentwire.ResizeBody{Type: "resize", Cols: cols, Rows: rows})
	return t.conn.WriteMessage(websocket.TextMessage, b)
}

func (t *wsTTY) Close() error { return t.conn.Close() }
