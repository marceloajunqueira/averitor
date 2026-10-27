package aiproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
)

// KeySource entrega o endereço, o modelo, os preços e o segredo de uma chave de IA (aikeys.Service.Resolve).
type KeySource interface {
	Resolve(ctx context.Context, orgID, id string) (aikeys.AI, string, error)
}

// Server é o proxy: recebe as chamadas dos ambientes com a credencial, troca-a pela chave real e repassa ao provedor, medindo o uso.
// O ambiente nunca vê a chave real, e nenhum cabeçalho dele chega ao provedor.
type Server struct {
	Creds *Credentials
	Keys  KeySource
	// Tenant descobre o tenant pelo prefixo do token (no standalone, sempre o único).
	Tenant func(prefix string) (tenantID string, ok bool)
	// Holder devolve a pessoa que detém o editor do ambiente agora ("" se ninguém); a chamada é atribuída a ela.
	Holder func(ctx context.Context, tenantID, workspaceID string) string
	// Active diz se o tenant pode usar o modelo (suspenso não pode); sem ele, vale sempre.
	Active func(ctx context.Context, tenantID string) bool
	Events *Recorder
	Log    *slog.Logger

	Transport http.RoundTripper // padrão: http.DefaultTransport
	MaxBody   int64             // tamanho máximo do pedido (padrão 20 MB)
	PerApp    int               // chamadas simultâneas por ambiente (padrão 8)
	Idle      time.Duration     // corte por inatividade da resposta (padrão 120 s)
	Now       func() time.Time

	mu       sync.Mutex
	slots    map[string]chan struct{}
	noUsage  map[string]bool // chaves cujo provedor recusou stream_options: não se injeta mais
	holders  map[string]holderEntry
	authFail map[string]*authFails // falhas de credencial por origem (ver authlimit.go)
}

type holderEntry struct {
	user    string
	expires time.Time
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Erros no formato da OpenAI: é o que os agentes sabem mostrar.
func writeError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": "averitor_proxy_error", "code": code}})
}

type route int

const (
	routeNone route = iota
	routeForward
	routeModels
)

// classify aceita só as rotas de IA do contrato; o resto é 404.
func classify(method, path string) route {
	switch {
	case path == "/v1/models" && method == http.MethodGet:
		return routeModels
	case method != http.MethodPost:
		return routeNone
	case path == "/v1/chat/completions", path == "/v1/responses", path == "/v1/embeddings", path == "/v1/completions",
		path == "/openai/v1/chat/completions", path == "/openai/v1/responses", path == "/openai/v1/embeddings":
		return routeForward
	case strings.HasPrefix(path, "/openai/deployments/") && (strings.HasSuffix(path, "/chat/completions") || strings.HasSuffix(path, "/embeddings") || strings.HasSuffix(path, "/completions")):
		return routeForward
	}
	return routeNone
}

// upstream monta o endereço no provedor a partir do que o ambiente pediu.
func upstream(ai aikeys.AI, path, rawQuery string) (string, bool) {
	base := strings.TrimRight(ai.BaseURL, "/")
	azure := aikeys.IsAzure(ai.BaseURL)
	if azure {
		base = aikeys.AzureV1URL(ai.BaseURL)
	}
	var target string
	switch {
	case strings.HasPrefix(path, "/openai/v1/"):
		target = base + strings.TrimPrefix(path, "/openai/v1")
	case strings.HasPrefix(path, "/v1/"):
		target = base + strings.TrimPrefix(path, "/v1")
	case strings.HasPrefix(path, "/openai/deployments/") && azure:
		u, err := url.Parse(ai.BaseURL)
		if err != nil || u.Host == "" {
			return "", false
		}
		target = u.Scheme + "://" + u.Host + path
	default:
		return "", false
	}
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	return target, true
}

func credentialOf(r *http.Request) string {
	if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return strings.TrimSpace(r.Header.Get("api-key"))
}

func (s *Server) holderOf(ctx context.Context, tenantID, workspaceID string) string {
	if s.Holder == nil {
		return ""
	}
	key := tenantID + "/" + workspaceID
	now := s.now()
	s.mu.Lock()
	if e, ok := s.holders[key]; ok && now.Before(e.expires) {
		s.mu.Unlock()
		return e.user
	}
	s.mu.Unlock()
	user := s.Holder(ctx, tenantID, workspaceID)
	s.mu.Lock()
	if s.holders == nil {
		s.holders = map[string]holderEntry{}
	}
	s.holders[key] = holderEntry{user: user, expires: now.Add(10 * time.Second)}
	s.mu.Unlock()
	return user
}

func (s *Server) acquire(appID string) (release func(), inflight int, ok bool) {
	n := s.PerApp
	if n <= 0 {
		n = 8
	}
	s.mu.Lock()
	if s.slots == nil {
		s.slots = map[string]chan struct{}{}
	}
	ch := s.slots[appID]
	if ch == nil {
		ch = make(chan struct{}, n)
		s.slots[appID] = ch
	}
	s.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, len(ch), true
	default:
		return nil, len(ch), false
	}
}

func (s *Server) skipUsage(keyID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noUsage[keyID]
}

func (s *Server) rejectUsage(keyID string) {
	s.mu.Lock()
	if s.noUsage == nil {
		s.noUsage = map[string]bool{}
	}
	s.noUsage[keyID] = true
	s.mu.Unlock()
}

// ServeHTTP implementa http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
		return
	}
	rt := classify(r.Method, r.URL.Path)
	if rt == routeNone {
		writeError(w, http.StatusNotFound, "ai.route_not_found", "Esta rota de IA não é atendida pelo Averitor.")
		return
	}
	origin := originOf(r)
	if s.authBlocked(origin) {
		writeError(w, http.StatusTooManyRequests, "ai.too_many_attempts", "Muitas tentativas com credencial inválida. Tente de novo em instantes.")
		return
	}
	token := credentialOf(r)
	prefix, ok := PrefixOf(token)
	var tenantID string
	if ok && s.Tenant != nil {
		tenantID, ok = s.Tenant(prefix)
	}
	var cred *Credential
	if ok {
		var err error
		if cred, err = s.Creds.Lookup(r.Context(), tenantID, token); err != nil {
			ok = false
			if !errors.Is(err, ErrCredential) {
				s.log().Warn("não foi possível conferir a credencial de IA", "err", err)
				writeError(w, http.StatusServiceUnavailable, "ai.unavailable", "A IA está indisponível agora. Tente de novo em instantes.")
				return
			}
		}
	}
	if !ok {
		s.authFailed(origin)
		writeError(w, http.StatusUnauthorized, "ai.credential_invalid", "A credencial de IA deste ambiente não vale mais. Desligue e ligue o ambiente de novo.")
		return
	}
	ctx := orgctx.With(r.Context(), tenantID)
	if s.Active != nil && !s.Active(ctx, tenantID) {
		writeError(w, http.StatusForbidden, "tenant.suspended", "Este ambiente está suspenso.")
		return
	}
	ai, secret, err := s.Keys.Resolve(ctx, tenantID, cred.AIKeyID)
	if err != nil {
		if errors.Is(err, aikeys.ErrNotFound) {
			writeError(w, http.StatusBadGateway, "ai.key_missing", "A chave de IA deste app foi removida. Peça ao admin para escolher outra.")
			return
		}
		s.log().Warn("não foi possível ler a chave de IA", "app", cred.AppID, "err", err)
		writeError(w, http.StatusServiceUnavailable, "ai.unavailable", "A IA está indisponível agora. Tente de novo em instantes.")
		return
	}
	if rt == routeModels {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": ai.Model, "object": "model", "created": 0, "owned_by": "averitor"}}})
		return
	}
	target, ok := upstream(ai, r.URL.Path, r.URL.RawQuery)
	if !ok {
		writeError(w, http.StatusNotFound, "ai.route_not_found", "Esta rota de IA não existe para o modelo deste app.")
		return
	}
	release, inflight, ok := s.acquire(cred.AppID)
	if !ok {
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusTooManyRequests, "ai.too_many_requests", "Há chamadas de IA demais ao mesmo tempo neste ambiente. Aguarde um instante.")
		return
	}
	defer release()

	limit := s.MaxBody
	if limit <= 0 {
		limit = 20 << 20
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "ai.body_too_large", "O pedido à IA é grande demais.")
		return
	}
	meta := readRequest(body)
	if meta.Model == "" {
		meta.Model = ai.Model
	}
	(&call{s: s, cred: cred, ai: ai, secret: secret, target: target, path: r.URL.Path, model: meta.Model, stream: meta.Stream, orig: body, start: s.now(),
		meta: meta, inflight: inflight}).run(ctx, w, r)
}

type call struct {
	s      *Server
	cred   *Credential
	ai     aikeys.AI
	secret string
	target string
	path   string
	model  string
	stream bool
	orig   []byte
	start  time.Time
	meta   requestMeta
	// inflight é quantas chamadas deste ambiente estavam em andamento ao começar esta (contando ela).
	inflight int
	// limits são os cabeçalhos de limite da resposta do provedor, em texto.
	limits string
}

func (c *call) newRequest(ctx context.Context, body []byte, accept string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "averitor-ai-proxy")
	req.Header.Set("Authorization", "Bearer "+c.secret)
	if aikeys.IsAzure(c.ai.BaseURL) {
		req.Header.Set("api-key", c.secret)
	}
	return req, nil
}

var hopByHop = map[string]bool{"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Set-Cookie": true, "Content-Length": true}

func (c *call) run(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	s := c.s
	body, injected := c.orig, false
	if c.stream && strings.HasSuffix(c.path, "/chat/completions") && !s.skipUsage(c.cred.AIKeyID) {
		body, injected = withIncludeUsage(c.orig)
	}
	tr := s.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	client := &http.Client{Transport: tr}
	idle := s.Idle
	if idle <= 0 {
		idle = 120 * time.Second
	}
	uctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(idle, cancel)
	defer timer.Stop()

	send := func(b []byte) (*http.Response, error) {
		req, err := c.newRequest(uctx, b, r.Header.Get("Accept"))
		if err != nil {
			return nil, err
		}
		return client.Do(req)
	}
	resp, err := send(body)
	if err == nil && injected && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity) {
		// o provedor pode recusar stream_options: aprende, repete sem ela e passa a estimar o uso dessa chave
		peek, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if strings.Contains(strings.ToLower(string(peek)), "stream_options") {
			s.rejectUsage(c.cred.AIKeyID)
			injected = false
			resp, err = send(c.orig)
		} else {
			resp = &http.Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: io.NopCloser(bytes.NewReader(peek))}
		}
	}
	if err != nil {
		msg := "O provedor de IA não respondeu."
		if errors.Is(uctx.Err(), context.Canceled) && ctx.Err() == nil {
			msg = "O provedor de IA parou de responder (sem dados por " + idle.String() + ")."
		}
		c.record(ctx, 502, Usage{}, providers.Redact(err.Error()))
		writeError(w, http.StatusBadGateway, "ai.upstream_unreachable", msg)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		// um erro pode ecoar o cabeçalho de autorização; a chave real nunca chega ao ambiente, nem por aí
		eb, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body = io.NopCloser(bytes.NewReader(bytes.ReplaceAll(eb, []byte(c.secret), []byte("***"))))
	}

	c.limits = limitHeaders(resp.Header)
	sse := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	for k, v := range resp.Header {
		if !hopByHop[http.CanonicalHeaderKey(k)] {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(resp.StatusCode)
	meter := NewMeter(sse)
	var errText bytes.Buffer
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	var copyErr error
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			timer.Reset(idle)
			meter.Write(buf[:n])
			if resp.StatusCode >= 400 && errText.Len() < 2048 {
				errText.Write(buf[:min(n, 2048-errText.Len())])
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				copyErr = werr
				break
			}
			_ = rc.Flush()
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				copyErr = rerr
			}
			break
		}
	}
	errMsg := ""
	switch {
	case resp.StatusCode >= 400:
		errMsg = excerpt(errText.String())
	case copyErr != nil && ctx.Err() != nil:
		errMsg = "interrompida pelo ambiente"
	case copyErr != nil && errors.Is(uctx.Err(), context.Canceled):
		errMsg = "o provedor parou de enviar dados por " + idle.String()
	case copyErr != nil:
		errMsg = "resposta interrompida: " + providers.Redact(copyErr.Error())
	}
	var u Usage
	if resp.StatusCode < 400 {
		u = meter.Result(int64(len(c.orig)))
	}
	c.record(ctx, resp.StatusCode, u, errMsg)
}

// limitHeaders junta, em uma linha, os cabeçalhos da resposta que dizem algo sobre limites (Retry-After, x-ratelimit-*, os da
// Azure) e os ids de requisição, que o suporte do provedor pede. Nenhum deles carrega segredo.
func limitHeaders(h http.Header) string {
	var parts []string
	for k, v := range h {
		lk := strings.ToLower(k)
		if limitHeader(lk) && len(v) > 0 {
			parts = append(parts, lk+"="+strings.TrimSpace(v[0]))
		}
	}
	sort.Strings(parts)
	out := providers.Redact(strings.Join(parts, "; "))
	if r := []rune(out); len(r) > 600 {
		out = string(r[:600]) + "…"
	}
	return out
}

func limitHeader(k string) bool {
	for _, p := range []string{"retry-after", "x-ratelimit", "x-rate", "ratelimit", "azure-openai", "apim", "x-ms-", "x-request-id", "openai-processing-ms"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// excerpt guarda o começo do erro do provedor, em uma linha e sem segredos.
func excerpt(s string) string {
	s = providers.Redact(strings.Join(strings.Fields(s), " "))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func (c *call) record(ctx context.Context, status int, u Usage, errMsg string) {
	if c.s.Events == nil {
		return
	}
	var cost int64
	if status < 400 {
		cost = CostMicros(c.ai, u)
	}
	c.s.Events.Record(Event{
		TenantID: c.cred.TenantID, At: c.start, AppID: c.cred.AppID, UserID: c.s.holderOf(context.WithoutCancel(ctx), c.cred.TenantID, c.cred.WorkspaceID),
		KeyID: c.cred.AIKeyID, Model: c.model, Path: c.path, Usage: u, CostMicros: cost, Streamed: c.stream, Status: status,
		LatencyMs: c.s.now().Sub(c.start).Milliseconds(), Err: errMsg,
		RequestBytes: int64(len(c.orig)), MaxTokens: c.meta.MaxTokens, Messages: c.meta.Messages, Tools: c.meta.Tools, Concurrent: c.inflight, Limits: c.limits,
	})
}
