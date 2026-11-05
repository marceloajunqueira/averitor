package wshosts

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/secrets"
)

// Erros do serviço de hosts.
var (
	ErrBadAddress    = errors.New("host.bad_address")
	ErrDuplicate     = errors.New("host.duplicate")
	ErrTestFailed    = errors.New("host.not_ready")
	ErrNeedsTestable = errors.New("host.not_remote")
)

// AgentProber é o que o teste de conexão precisa do cliente do agente (agentclient.Client).
type AgentProber interface {
	StatusFull(ctx context.Context) (*agentwire.Status, error)
}

// Check é um item do teste de conexão.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	// Warning marca itens que não reprovam o host (por exemplo, sem encaminhador de IA).
	Warning bool `json:"warning,omitempty"`
	// Pending marca um item ainda em andamento (o download da imagem): a tela mostra "baixando" e repete o teste sozinha.
	Pending bool `json:"pending,omitempty"`
}

// TestResult é o resultado do teste de conexão (FR-002).
type TestResult struct {
	OK      bool    `json:"ok"`
	Pending bool    `json:"pending,omitempty"`
	Checks  []Check `json:"checks"`
}

// imagePull é o download da imagem do ambiente num host, feito em segundo plano pelo teste de conexão.
type imagePull struct {
	done bool
	err  error
}

// InstallInfo é o que o super admin precisa para instalar o agente; o token só aparece uma vez.
type InstallInfo struct {
	Token string            `json:"token"`
	Env   map[string]string `json:"env"`
}

// Service é o registro de hosts visto pela operação: cadastrar, testar, ativar, girar credenciais, esvaziar e remover.
type Service struct {
	Store  *Store
	Router *Router
	Sealer secrets.Sealer
	// AIUpstream é o endereço HTTPS do proxy de IA da central (AI_PROXY_PUBLIC_URL), repassado ao agente.
	AIUpstream string
	Now        func() time.Time

	pullMu sync.Mutex
	pulls  map[string]*imagePull
}

// forgetFinishedPull descarta o resultado de um download já concluído, quando o teste viu a imagem no host antes de lê-lo.
func (s *Service) forgetFinishedPull(hostID string) {
	s.pullMu.Lock()
	defer s.pullMu.Unlock()
	if p := s.pulls[hostID]; p != nil && p.done {
		delete(s.pulls, hostID)
	}
}

// pullImage cuida do download da imagem num host sem prender o pedido (um download leva minutos e o túnel corta pedidos longos).
// A primeira chamada o inicia; as seguintes dizem se ainda corre (pending), e a que encontra o fim devolve a falha uma vez só
// (o teste seguinte tenta de novo) ou ok=true quando deu certo.
func (s *Service) pullImage(ctx context.Context, hostID string, rt HostRuntime, ref string) (pending bool, ok bool, err error) {
	s.pullMu.Lock()
	defer s.pullMu.Unlock()
	if s.pulls == nil {
		s.pulls = map[string]*imagePull{}
	}
	p := s.pulls[hostID]
	switch {
	case p == nil:
		p = &imagePull{}
		s.pulls[hostID] = p
		go func() {
			pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
			defer cancel()
			err := rt.CheckImage(pctx, ref)
			s.pullMu.Lock()
			p.done, p.err = true, err
			s.pullMu.Unlock()
		}()
		return true, false, nil
	case !p.done:
		return true, false, nil
	}
	delete(s.pulls, hostID)
	return false, p.err == nil, p.err
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NormalizeAddress valida a URL HTTPS do agente e devolve a forma canônica (sem barra final, sem caminho, sem credenciais).
func NormalizeAddress(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", ErrBadAddress
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) { // http só para testes locais
		return "", ErrBadAddress
	}
	if p := strings.Trim(u.Path, "/"); p != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrBadAddress
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func isLoopback(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

// NormalizeOrigins valida as origens autorizadas (IPs ou CIDRs, no máximo 16) e devolve a forma canônica para o AGENT_ALLOW_CIDR.
func NormalizeOrigins(items []string) (string, error) {
	out, err := agentwire.NormalizeAllow(strings.Join(items, ","))
	if err != nil {
		return "", ErrBadOrigin
	}
	return out, nil
}

// WithOrigins acrescenta o AGENT_ALLOW_CIDR ao ambiente de instalação quando o host tem origens autorizadas.
func WithOrigins(info InstallInfo, origins string) InstallInfo {
	if origins != "" {
		info.Env["AGENT_ALLOW_CIDR"] = origins
	}
	return info
}

func (s *Service) install(token string) InstallInfo {
	env := map[string]string{"AGENT_TOKEN": token}
	if s.AIUpstream != "" {
		env["AI_UPSTREAM"] = s.AIUpstream
	}
	return InstallInfo{Token: token, Env: env}
}

// Create cadastra um host remoto (desativado) e devolve as informações de instalação, com o token em claro uma única vez.
func (s *Service) Create(ctx context.Context, name, address string, memPct, diskPct int) (*Host, InstallInfo, error) {
	addr, err := NormalizeAddress(address)
	if err != nil {
		return nil, InstallInfo{}, err
	}
	var n int
	if err := s.Store.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspace_hosts WHERE address = ? AND state <> 'lost'`, addr).Scan(&n); err != nil {
		return nil, InstallInfo{}, err
	}
	if n > 0 {
		return nil, InstallInfo{}, ErrDuplicate
	}
	token, err := newToken()
	if err != nil {
		return nil, InstallInfo{}, err
	}
	enc, err := s.Sealer.Seal(ctx, []byte(token))
	if err != nil {
		return nil, InstallInfo{}, err
	}
	h := &Host{Name: strings.TrimSpace(name), Address: addr, SecretEnc: enc, MemLimitPct: memPct, DiskLimitPct: diskPct}
	if err := s.Store.Create(ctx, h); err != nil {
		return nil, InstallInfo{}, err
	}
	return h, s.install(token), nil
}

// RotateCredentials gera um novo token; o antigo deixa de valer quando o agente reiniciar com o novo.
func (s *Service) RotateCredentials(ctx context.Context, id string) (InstallInfo, error) {
	h, err := s.Store.Get(ctx, id)
	if err != nil {
		return InstallInfo{}, err
	}
	if h.Kind != KindRemote {
		return InstallInfo{}, ErrNeedsTestable
	}
	token, err := newToken()
	if err != nil {
		return InstallInfo{}, err
	}
	enc, err := s.Sealer.Seal(ctx, []byte(token))
	if err != nil {
		return InstallInfo{}, err
	}
	if err := s.Store.SetSecret(ctx, id, enc); err != nil {
		return InstallInfo{}, err
	}
	return s.install(token), nil
}

// Test faz o teste de conexão (FR-002) e, se o agente respondeu, guarda a capacidade e as versões que ele informou.
func (s *Service) Test(ctx context.Context, id string) (*TestResult, error) {
	h, err := s.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if h.Kind != KindRemote {
		return nil, ErrNeedsTestable
	}
	if h.State == StateLost {
		return nil, ErrIsLost
	}
	res := &TestResult{}
	add := func(name string, ok bool, detail string) {
		res.Checks = append(res.Checks, Check{Name: name, OK: ok, Detail: detail})
	}
	warn := func(name, detail string) {
		res.Checks = append(res.Checks, Check{Name: name, OK: true, Warning: true, Detail: detail})
	}
	rt, err := s.Router.runtimeOf(h)
	if err != nil {
		add("connection", false, "não foi possível abrir as credenciais do host")
		return res, nil
	}
	p, ok := rt.(AgentProber)
	if !ok {
		add("connection", false, "o host não é um agente")
		return res, nil
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	st, err := p.StatusFull(tctx)
	pullErr, pulling := error(nil), false
	if err == nil && st.ImageDigest != "" {
		s.forgetFinishedPull(h.ID)
	}
	if err == nil && st.DockerOK && st.ImageDigest == "" && st.ImageRef != "" {
		// o agente só baixa a imagem ao ligar o primeiro ambiente, e o host só recebe ambientes depois de aprovado: baixa-a agora
		var done bool
		pulling, done, pullErr = s.pullImage(ctx, h.ID, rt, st.ImageRef)
		if done {
			if again, serr := p.StatusFull(tctx); serr == nil {
				st = again
			}
		}
	}
	if errors.Is(err, agentwire.ErrOriginForbidden) {
		add("connection", false, "origem não autorizada: o agente só aceita as origens de AGENT_ALLOW_CIDR; inclua o endereço de onde a central acessa o servidor")
		return res, nil
	}
	if err != nil {
		add("connection", false, safeReason(err))
		return res, nil
	}
	add("connection", true, "")
	add("docker", st.DockerOK, docker2(st))
	compat := st.APIVersion >= MinAPIVersion && st.APIVersion <= APIVersion
	add("version", compat, fmt.Sprintf("agente %s, contrato %d (a central fala %d)", st.AgentVersion, st.APIVersion, APIVersion))

	localArch := ""
	if ls, err := s.Router.Local.Status(ctx); err == nil && ls != nil {
		localArch = ls.Arch
	}
	if localArch != "" && st.Arch != "" && st.Arch != localArch {
		// o host funciona (as imagens são multiarquitetura); só não dá para copiar dados entre arquiteturas (ver archMismatch)
		warn("arch", fmt.Sprintf("%s (a central é %s): vale para ambientes novos; mover dados entre servidores de arquiteturas diferentes fica bloqueado", st.Arch, localArch))
	} else {
		add("arch", true, st.Arch)
	}
	add("memory", st.MemTotal > 0, humanBytes(st.MemTotal))
	add("disk", st.DiskFree > 0, humanBytes(st.DiskFree)+" livres")
	switch {
	case st.ImageDigest != "":
		add("image", true, st.ImageRef)
	case pulling:
		res.Checks = append(res.Checks, Check{Name: "image", Pending: true, Detail: "baixando a imagem no servidor; pode levar alguns minutos"})
	case pullErr != nil:
		add("image", false, fmt.Sprintf("não foi possível baixar %s no servidor: %s", st.ImageRef, safeReason(pullErr)))
	default:
		add("image", false, fmt.Sprintf("%s não está no servidor", st.ImageRef))
	}
	add("permissions", hasAll(st.Features, "web", "tty", "backups"), strings.Join(st.Features, ", "))

	// o mesmo servidor cadastrado duas vezes, ou o servidor local cadastrado como remoto (mesmo Docker, endereços diferentes)
	dup, detail := s.duplicate(ctx, h, st.DockerID)
	add("unique", !dup, detail)

	if !st.AIForward {
		warn("ai", "o agente não tem AI_UPSTREAM: os ambientes deste host ficam sem IA")
	}
	res.OK = true
	for _, c := range res.Checks {
		res.OK = res.OK && c.OK
		res.Pending = res.Pending || c.Pending
	}
	if err := s.Store.RecordStatus(ctx, id, StatusInfo{
		AgentVersion: st.AgentVersion, APIVersion: st.APIVersion, DockerVersion: st.DockerVersion, DockerID: st.DockerID, Arch: st.Arch,
		MemTotal: st.MemTotal, MemAvailable: st.MemAvailable, DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, EnvMemUsed: st.EnvMemUsed, CPUs: st.CPUs, CPUPercent: st.CPUPercent,
		ImageRef: st.ImageRef, ImageDigest: st.ImageDigest,
	}); err != nil {
		return nil, err
	}
	return res, nil
}

func docker2(st *agentwire.Status) string {
	if st.DockerOK {
		return st.DockerVersion
	}
	return "o Docker do host não responde"
}

func hasAll(have []string, want ...string) bool {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

func humanBytes(n int64) string {
	const g = 1 << 30
	if n >= g {
		return fmt.Sprintf("%.1f GiB", float64(n)/g)
	}
	return fmt.Sprintf("%d MiB", n>>20)
}

// safeReason resume o erro do teste sem endereços nem credenciais.
func safeReason(err error) string {
	var hu *HostUnavailableError
	switch {
	case errors.As(err, &hu) && hu.Err != nil:
		return hu.Err.Error()
	case errors.As(err, new(*docker.UnavailableError)):
		return "o Docker do host não responde"
	default:
		return truncate(err.Error(), 160)
	}
}

// duplicate diz se o Docker do host é o do servidor local ou o de outro host cadastrado.
func (s *Service) duplicate(ctx context.Context, h *Host, dockerID string) (bool, string) {
	if dockerID == "" {
		return false, ""
	}
	list, err := s.Store.List(ctx)
	if err != nil {
		return false, ""
	}
	for _, o := range list {
		if o.ID == h.ID || o.State == StateLost {
			continue
		}
		id := o.DockerID
		if o.Kind == KindLocal && id == "" {
			if st, err := s.Router.Local.Status(ctx); err == nil && st != nil {
				id = st.DockerID
			}
		}
		if id == dockerID {
			if o.Kind == KindLocal {
				return true, "este é o servidor local, que já é um host"
			}
			return true, "este servidor já está cadastrado como " + o.Name
		}
	}
	return false, ""
}

// SetState muda o estado manual do host. Ativar um host remoto exige um teste de conexão aprovado agora (FR-002).
func (s *Service) SetState(ctx context.Context, id, to string) (*TestResult, error) {
	h, err := s.Store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if to == StateAvailable && h.Kind == KindRemote && h.State != StateAvailable && h.State != StateDraining {
		res, err := s.Test(ctx, id)
		if err != nil {
			return nil, err
		}
		if !res.OK {
			return res, ErrTestFailed
		}
		return res, s.Store.SetState(ctx, id, to)
	}
	return nil, s.Store.SetState(ctx, id, to)
}

// Erros de declarar um host perdido.
var (
	ErrConfirmName  = errors.New("host.confirm_name")
	ErrReasonNeeded = errors.New("host.reason_needed")
)

// MarkLost declara o host perdido: pede o nome do host como confirmação e um motivo. Irreversível; os ambientes dele passam a
// "perdidos" (o registro e a auditoria ficam) e nada é recriado sozinho.
func (s *Service) MarkLost(ctx context.Context, id, confirm, reason string) error {
	h, err := s.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if h.Kind == KindLocal {
		return ErrLocalFixed
	}
	if strings.TrimSpace(confirm) != h.Name {
		return ErrConfirmName
	}
	if strings.TrimSpace(reason) == "" {
		return ErrReasonNeeded
	}
	return s.Store.MarkLost(ctx, id, strings.TrimSpace(reason))
}
