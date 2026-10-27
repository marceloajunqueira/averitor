package aiproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
)

const realSecret = "sk-REAL-segredo-do-provedor"

type upstreamReq struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

type fakeUpstream struct {
	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []upstreamReq
	handler http.HandlerFunc
}

func newUpstream(t *testing.T, h http.HandlerFunc) *fakeUpstream {
	t.Helper()
	u := &fakeUpstream{handler: h}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.reqs = append(u.reqs, upstreamReq{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), b})
		u.mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		u.handler(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *fakeUpstream) requests() []upstreamReq {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]upstreamReq(nil), u.reqs...)
}

// rewrite manda qualquer endereço do provedor para o servidor falso, mantendo caminho e consulta, e guarda o host pedido.
type rewrite struct {
	to       string
	mu       sync.Mutex
	hostSeen string
}

func (rw *rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	rw.mu.Lock()
	rw.hostSeen = r.URL.Host
	rw.mu.Unlock()
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host = "http", strings.TrimPrefix(rw.to, "http://")
	return http.DefaultTransport.RoundTrip(r2)
}

type fakeKeys struct {
	mu   sync.Mutex
	keys map[string]aikeys.AI
}

func (f *fakeKeys) Resolve(_ context.Context, _ string, id string) (aikeys.AI, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ai, ok := f.keys[id]
	if !ok {
		return aikeys.AI{}, "", aikeys.ErrNotFound
	}
	return ai, realSecret, nil
}

type env struct {
	t      *testing.T
	d      *db.DB
	org    string
	up     *fakeUpstream
	rw     *rewrite
	keys   *fakeKeys
	creds  *Credentials
	rec    *Recorder
	srv    *Server
	proxy  *httptest.Server
	token  string
	stop   context.CancelFunc
	active bool
}

func newEnv(t *testing.T, h http.HandlerFunc) *env {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	e := &env{t: t, d: d, org: org, active: true}
	e.up = newUpstream(t, h)
	e.rw = &rewrite{to: e.up.srv.URL}
	e.keys = &fakeKeys{keys: map[string]aikeys.AI{"k1": {BaseURL: "https://api.exemplo.com/v1", Model: "modelo-x", InputPrice: 3, OutputPrice: 15}}}
	e.creds = &Credentials{DB: d}
	e.rec = &Recorder{DB: d, FlushEvery: 20 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	e.stop = cancel
	go e.rec.Run(ctx)
	e.srv = &Server{
		Creds: e.creds, Keys: e.keys, Events: e.rec, Transport: e.rw,
		Tenant: func(prefix string) (string, bool) { return org, prefix == TenantPrefix(org) },
		Holder: func(_ context.Context, _, ws string) string {
			if ws == "ws1" {
				return "u-maria"
			}
			return ""
		},
		Active: func(context.Context, string) bool { return e.active },
	}
	e.proxy = httptest.NewServer(e.srv)
	t.Cleanup(e.proxy.Close)
	tok, err := e.creds.Issue(context.Background(), org, "app1", "ws1", "k1")
	if err != nil {
		t.Fatal(err)
	}
	e.token = tok
	t.Cleanup(cancel)
	return e
}

func (e *env) post(path, body string, hdr ...string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.proxy.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

// events para a gravação em lote e devolve os eventos gravados.
type row struct {
	App, User, Key, Model, Path, Err string
	In, Out, Cached, Cost            int64
	Est, Streamed, Status            int
}

func (e *env) events() []row {
	e.t.Helper()
	e.stop()
	e.rec.Wait()
	rows, err := e.d.Read.Query(`SELECT app_id, COALESCE(user_id,''), ai_key_id, model, path, error, tokens_in, tokens_out, tokens_cached, cost_micros, estimated, streamed, status FROM ai_usage_events ORDER BY at`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.App, &r.User, &r.Key, &r.Model, &r.Path, &r.Err, &r.In, &r.Out, &r.Cached, &r.Cost, &r.Est, &r.Streamed, &r.Status); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func readAll(t *testing.T, r *http.Response) string {
	t.Helper()
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const jsonReply = `{"id":"x","choices":[{"message":{"content":"olá"}}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"prompt_tokens_details":{"cached_tokens":0}}}`

func TestProxySwapsTheKeyDropsTheEnvironmentHeadersAndMeters(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req-1")
		_, _ = w.Write([]byte(jsonReply))
	})
	resp := e.post("/v1/chat/completions", `{"model":"modelo-x","messages":[{"role":"user","content":"oi"}]}`,
		"Cookie", "averitor_session=segredo", "X-Forwarded-For", "10.0.0.1", "X-Averitor-User-Email", "maria@acme.com", "OpenAI-Organization", "org-x")
	if resp.StatusCode != 200 || readAll(t, resp) != jsonReply || resp.Header.Get("X-Request-Id") != "req-1" {
		t.Fatalf("resposta = %d", resp.StatusCode)
	}
	reqs := e.up.requests()
	if len(reqs) != 1 {
		t.Fatalf("pedidos ao provedor = %d", len(reqs))
	}
	r := reqs[0]
	if r.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+realSecret || r.Header.Get("api-key") != "" {
		t.Errorf("pedido ao provedor: %s %v", r.Path, r.Header)
	}
	for _, h := range []string{"Cookie", "X-Forwarded-For", "X-Averitor-User-Email", "Openai-Organization"} {
		if r.Header.Get(h) != "" {
			t.Errorf("o cabeçalho %s do ambiente chegou ao provedor", h)
		}
	}
	if strings.Contains(string(r.Body), "avt_") {
		t.Error("a credencial do ambiente não pode ir ao provedor")
	}
	ev := e.events()
	if len(ev) != 1 {
		t.Fatalf("eventos = %+v", ev)
	}
	// 1000×3 + 500×15 = 10500 micro-dólares
	want := row{App: "app1", User: "u-maria", Key: "k1", Model: "modelo-x", Path: "/v1/chat/completions", In: 1000, Out: 500, Cost: 10500, Status: 200}
	if ev[0] != want {
		t.Errorf("evento = %+v, esperado %+v", ev[0], want)
	}
}

func TestProxyNeverShowsTheRealKeyToTheEnvironment(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		// um provedor que ecoa o cabeçalho de autorização no erro (acontece em alguns gateways)
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"chave inválida: ` + r.Header.Get("Authorization") + `"}`))
	})
	resp := e.post("/v1/chat/completions", `{"model":"m"}`)
	body := readAll(t, resp)
	if resp.StatusCode != 401 || !strings.Contains(body, "chave inválida") {
		t.Fatalf("o erro do provedor deve chegar ao ambiente: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, realSecret) {
		t.Errorf("o ambiente recebeu a chave real: %s", body)
	}
	ev := e.events()
	if strings.Contains(ev[0].Err, realSecret) {
		t.Errorf("o erro gravado vazou a chave: %q", ev[0].Err)
	}
}

func TestProxyStreamsChunksAsTheyArriveAndReadsTheFinalUsage(t *testing.T) {
	gate := make(chan struct{})
	var got []byte
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Olá\"}}],\"usage\":null}\n\n"))
		fl.Flush()
		<-gate
		_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":40}}\n\ndata: [DONE]\n\n"))
		fl.Flush()
	})
	resp := e.post("/v1/chat/completions", `{"model":"modelo-x","stream":true,"messages":[]}`, "Accept", "text/event-stream")
	rd := bufio.NewReader(resp.Body)
	first := make(chan string, 1)
	go func() { l, _ := rd.ReadString('\n'); first <- l }()
	select {
	case l := <-first:
		if !strings.Contains(l, "Olá") {
			t.Fatalf("primeiro pedaço = %q", l)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("o streaming deve chegar ao ambiente antes de o provedor terminar")
	}
	close(gate)
	rest, _ := io.ReadAll(rd)
	resp.Body.Close()
	if !strings.Contains(string(rest), "[DONE]") {
		t.Errorf("fim do streaming = %q", rest)
	}
	var sent map[string]any
	if err := json.Unmarshal(got, &sent); err != nil || sent["stream_options"].(map[string]any)["include_usage"] != true {
		t.Errorf("o pedido ao provedor deveria pedir o uso: %s", got)
	}
	ev := e.events()
	if len(ev) != 1 || ev[0].In != 200 || ev[0].Out != 40 || ev[0].Est != 0 || ev[0].Streamed != 1 || ev[0].Cost != 200*3+40*15 {
		t.Errorf("evento = %+v", ev)
	}
}

func TestProxyLearnsWhenAProviderRejectsStreamOptions(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "stream_options") {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: stream_options"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"abcdefgh\"}}]}\n\ndata: [DONE]\n\n"))
	})
	for i := 0; i < 2; i++ {
		resp := e.post("/v1/chat/completions", `{"model":"m","stream":true,"messages":[{"role":"user","content":"1234567890123456"}]}`)
		if resp.StatusCode != 200 || !strings.Contains(readAll(t, resp), "abcdefgh") {
			t.Fatalf("chamada %d deveria funcionar apesar de o provedor recusar stream_options", i)
		}
	}
	// 1ª chamada: tenta com, recusa, repete sem (2 pedidos); 2ª: já vai sem (1 pedido)
	if n := len(e.up.requests()); n != 3 {
		t.Errorf("pedidos ao provedor = %d, esperado 3", n)
	}
	ev := e.events()
	if len(ev) != 2 || ev[0].Est != 1 || ev[1].Est != 1 || ev[0].Status != 200 || ev[0].Out != 2 {
		t.Errorf("eventos (devem ser estimados) = %+v", ev)
	}
}

func TestProxyUsesAzurePathsAndHeaders(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(jsonReply))
	})
	e.keys.keys["k1"] = aikeys.AI{BaseURL: "https://meu-recurso.openai.azure.com", Model: "gpt-x"}
	for _, path := range []string{"/v1/chat/completions", "/openai/v1/chat/completions"} {
		if resp := e.post(path, `{"model":"gpt-x"}`); resp.StatusCode != 200 {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
	}
	if resp := e.post("/openai/deployments/gpt-x/chat/completions?api-version=2024-10-21", `{}`); resp.StatusCode != 200 {
		t.Fatalf("deployments = %d", resp.StatusCode)
	}
	reqs := e.up.requests()
	if len(reqs) != 3 {
		t.Fatalf("pedidos = %d", len(reqs))
	}
	for _, r := range reqs[:2] {
		if r.Path != "/openai/v1/chat/completions" {
			t.Errorf("caminho no Azure = %s", r.Path)
		}
	}
	if reqs[2].Path != "/openai/deployments/gpt-x/chat/completions" || reqs[2].Query != "api-version=2024-10-21" {
		t.Errorf("caminho do deployment = %s?%s", reqs[2].Path, reqs[2].Query)
	}
	for _, r := range reqs {
		if r.Header.Get("api-key") != realSecret || r.Header.Get("Authorization") != "Bearer "+realSecret {
			t.Errorf("cabeçalhos no Azure = %v", r.Header)
		}
	}
	if e.rw.hostSeen != "meu-recurso.openai.azure.com" {
		t.Errorf("host do provedor = %s", e.rw.hostSeen)
	}
	// deployments só existem para chaves Azure
	e.keys.keys["k1"] = aikeys.AI{BaseURL: "https://api.exemplo.com/v1", Model: "m"}
	e.creds.mu.Lock()
	e.creds.cache = nil
	e.creds.mu.Unlock()
	if resp := e.post("/openai/deployments/gpt-x/chat/completions", `{}`); resp.StatusCode != 404 {
		t.Errorf("deployments numa chave que não é Azure = %d", resp.StatusCode)
	}
}

func TestProxyRefusesWhatItShould(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	code := func(resp *http.Response) (int, string) {
		defer resp.Body.Close()
		var m struct {
			Error struct{ Code string }
		}
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m.Error.Code
	}
	good := e.token

	e.token = ""
	if c, k := code(e.post("/v1/chat/completions", `{}`)); c != 401 || k != "ai.credential_invalid" {
		t.Errorf("sem credencial = %d %s", c, k)
	}
	e.token = "avt_" + TenantPrefix(e.org) + "_" + strings.Repeat("a", 43)
	if c, _ := code(e.post("/v1/chat/completions", `{}`)); c != 401 {
		t.Errorf("credencial inventada = %d", c)
	}
	e.token = "avt_000000000000_" + strings.Repeat("a", 43)
	if c, _ := code(e.post("/v1/chat/completions", `{}`)); c != 401 {
		t.Errorf("tenant desconhecido = %d", c)
	}
	e.token = realSecret
	if c, _ := code(e.post("/v1/chat/completions", `{}`)); c != 401 {
		t.Errorf("a chave real não serve de credencial = %d", c)
	}
	e.token = good
	// api-key também vale (clientes do Azure)
	req, _ := http.NewRequest("POST", e.proxy.URL+"/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("api-key", good)
	resp, _ := http.DefaultClient.Do(req)
	if c, _ := code(resp); c != 200 {
		t.Errorf("api-key = %d", c)
	}
	// rotas fora do contrato
	for _, p := range []string{"/v1/files", "/v1/images/generations", "/admin", "/openai/deployments/x/files"} {
		if c, k := code(e.post(p, `{}`)); c != 404 || k != "ai.route_not_found" {
			t.Errorf("%s = %d %s", p, c, k)
		}
	}
	getReq, _ := http.NewRequest("GET", e.proxy.URL+"/v1/chat/completions", nil)
	getReq.Header.Set("Authorization", "Bearer "+good)
	if resp, _ := http.DefaultClient.Do(getReq); resp.StatusCode != 404 {
		t.Errorf("GET em rota de POST = %d", resp.StatusCode)
	}
	// tenant suspenso
	e.active = false
	if c, k := code(e.post("/v1/chat/completions", `{}`)); c != 403 || k != "tenant.suspended" {
		t.Errorf("suspenso = %d %s", c, k)
	}
	e.active = true
	// chave de IA removida
	delete(e.keys.keys, "k1")
	if c, k := code(e.post("/v1/chat/completions", `{}`)); c != 502 || k != "ai.key_missing" {
		t.Errorf("chave removida = %d %s", c, k)
	}
	if n := len(e.up.requests()); n != 1 { // só a chamada com api-key chegou ao provedor
		t.Errorf("recusas não podem chegar ao provedor: %d pedidos", n)
	}
}

func TestRevokingTheCredentialStopsTheEnvironmentAtOnceEvenWithCache(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 200 {
		t.Fatal("deveria valer antes de revogar")
	}
	if err := e.creds.RevokeWorkspace(context.Background(), e.org, "ws1"); err != nil {
		t.Fatal(err)
	}
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 401 {
		t.Errorf("revogada = %d", resp.StatusCode)
	}
	// ligar de novo emite outra, e a antiga continua sem valer
	old := e.token
	tok, err := e.creds.Issue(context.Background(), e.org, "app1", "ws1", "k1")
	if err != nil {
		t.Fatal(err)
	}
	e.token = tok
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 200 {
		t.Errorf("nova = %d", resp.StatusCode)
	}
	e.token = old
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 401 {
		t.Errorf("antiga = %d", resp.StatusCode)
	}
	// a credencial emitida de novo revoga a anterior do mesmo ambiente
	t2, _ := e.creds.Issue(context.Background(), e.org, "app1", "ws1", "k1")
	e.token = tok
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 401 {
		t.Errorf("emitir outra deve revogar a anterior: %d", resp.StatusCode)
	}
	e.token = t2
	// revogar a chave derruba todas
	if err := e.creds.RevokeKey(context.Background(), e.org, "k1"); err != nil {
		t.Fatal(err)
	}
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 401 {
		t.Errorf("chave revogada = %d", resp.StatusCode)
	}
}

func TestCredentialExpires(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	now := time.Now()
	e.creds.Now = func() time.Time { return now.Add(31 * 24 * time.Hour) }
	e.creds.mu.Lock()
	e.creds.cache = nil
	e.creds.mu.Unlock()
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 401 {
		t.Errorf("vencida = %d", resp.StatusCode)
	}
}

func TestProxyRecordsProviderErrorsWithoutChargingAndPassesThemThrough(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached for tokens per minute"}}`))
	})
	resp := e.post("/v1/chat/completions", `{"model":"m"}`)
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "7" || !strings.Contains(readAll(t, resp), "Rate limit") {
		t.Fatalf("o erro do provedor deve chegar intacto: %d", resp.StatusCode)
	}
	ev := e.events()
	if len(ev) != 1 || ev[0].Status != 429 || ev[0].Cost != 0 || ev[0].In != 0 || !strings.Contains(ev[0].Err, "Rate limit") {
		t.Errorf("evento = %+v", ev)
	}
}

func TestProxyReportsAnUnreachableProvider(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {})
	e.up.srv.Close()
	resp := e.post("/v1/chat/completions", `{}`)
	if resp.StatusCode != 502 || !strings.Contains(readAll(t, resp), "ai.upstream_unreachable") {
		t.Fatalf("provedor fora do ar = %d", resp.StatusCode)
	}
	if ev := e.events(); len(ev) != 1 || ev[0].Status != 502 || ev[0].Err == "" {
		t.Errorf("evento = %+v", ev)
	}
}

func TestProxyCutsAStreamThatStopsSendingData(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"oi\"}}]}\n\n"))
		w.(http.Flusher).Flush()
		select { // trava
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	e.srv.Idle = 150 * time.Millisecond
	start := time.Now()
	resp := e.post("/v1/chat/completions", `{"model":"m","stream":true}`)
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if time.Since(start) > 3*time.Second {
		t.Fatal("a chamada deveria ser cortada pela inatividade")
	}
	ev := e.events()
	if len(ev) != 1 || !strings.Contains(ev[0].Err, "parou de enviar dados") {
		t.Errorf("evento = %+v", ev)
	}
}

func TestProxyLimitsConcurrentCallsPerAppAndBodySize(t *testing.T) {
	release := make(chan struct{})
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { <-release; _, _ = w.Write([]byte(`{}`)) })
	e.srv.PerApp = 1
	first := make(chan int, 1)
	go func() { first <- e.post("/v1/chat/completions", `{}`).StatusCode }()
	deadline := time.Now().Add(2 * time.Second)
	for len(e.up.requests()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("segunda chamada simultânea = %d", resp.StatusCode)
	}
	close(release)
	if c := <-first; c != 200 {
		t.Errorf("primeira chamada = %d", c)
	}
	// depois que termina, a vaga volta
	if resp := e.post("/v1/chat/completions", `{}`); resp.StatusCode != 200 {
		t.Errorf("com a vaga livre = %d", resp.StatusCode)
	}
	e.srv.MaxBody = 100
	if resp := e.post("/v1/chat/completions", strings.Repeat("x", 500)); resp.StatusCode != 413 {
		t.Errorf("pedido grande = %d", resp.StatusCode)
	}
}

func TestProxyAnswersModelsWithoutCallingTheProvider(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { t.Error("não deveria chamar o provedor") })
	req, _ := http.NewRequest("GET", e.proxy.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := readAll(t, resp); resp.StatusCode != 200 || !strings.Contains(body, `"modelo-x"`) {
		t.Errorf("modelos = %d %s", resp.StatusCode, body)
	}
}

func TestEventsAreAttributedToWhoHoldsTheEditorAndDropWhenTheQueueIsFull(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(jsonReply)) })
	tok, _ := e.creds.Issue(context.Background(), e.org, "app2", "ws-vazio", "k1")
	e.token = tok
	e.post("/v1/chat/completions", `{}`).Body.Close()
	ev := e.events()
	if len(ev) != 1 || ev[0].App != "app2" || ev[0].User != "" {
		t.Errorf("sem ninguém no editor o consumo fica sem pessoa: %+v", ev)
	}
	small := &Recorder{DB: e.d, Buffer: 2}
	for i := 0; i < 5; i++ {
		small.Record(Event{TenantID: e.org})
	}
	if small.Dropped() != 3 {
		t.Errorf("descartados = %d", small.Dropped())
	}
}

func TestProxyRecordsWhatExplainsARateLimit(t *testing.T) {
	release := make(chan struct{})
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"hold"`) {
			<-release
		}
		w.Header().Set("Retry-After", "11")
		w.Header().Set("x-ratelimit-remaining-tokens", "0")
		w.Header().Set("x-ratelimit-limit-tokens", "100000")
		w.Header().Set("apim-request-id", "abc-123")
		w.Header().Set("Set-Cookie", "segredo=1")
		w.Header().Set("X-Irrelevante", "nao-entra")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit of 100000 tokens per minute reached"}}`))
	})
	// uma chamada presa e outra que chega junto: a segunda vê 2 chamadas em andamento
	first := make(chan struct{})
	go func() {
		e.post("/v1/chat/completions", `{"model":"m","hold":true,"max_tokens":512,"messages":[{"role":"user","content":"a"}]}`).Body.Close()
		close(first)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(e.up.requests()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	second := make(chan struct{})
	go func() {
		e.post("/v1/chat/completions", `{"model":"m","max_completion_tokens":8192,"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"}],"tools":[{},{}]}`).Body.Close()
		close(second)
	}()
	<-second
	close(release)
	<-first
	// o evento é gravado depois de a resposta chegar ao cliente: espera os dois entrarem, senão o stop pode passar na frente
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var n int
		_ = e.d.Read.QueryRow(`SELECT COUNT(*) FROM ai_usage_events`).Scan(&n)
		if n >= 2 {
			break
		}
	}

	e.stop()
	e.rec.Wait()
	rows, err := e.d.Read.Query(`SELECT max_tokens, messages, tools, concurrent, request_bytes, limits, status FROM ai_usage_events ORDER BY concurrent`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type ev struct {
		max, msgs, tools, conc, bytes int64
		limits                        string
		status                        int
	}
	var got []ev
	for rows.Next() {
		var x ev
		if err := rows.Scan(&x.max, &x.msgs, &x.tools, &x.conc, &x.bytes, &x.limits, &x.status); err != nil {
			t.Fatal(err)
		}
		got = append(got, x)
	}
	if len(got) != 2 {
		t.Fatalf("eventos = %+v", got)
	}
	a, b := got[0], got[1]
	if a.conc != 1 || a.max != 512 || a.msgs != 1 || a.status != 429 {
		t.Errorf("primeira chamada = %+v", a)
	}
	if b.conc != 2 || b.max != 8192 || b.msgs != 2 || b.tools != 2 || b.bytes == 0 {
		t.Errorf("segunda chamada (deveria ver a primeira em andamento) = %+v", b)
	}
	for _, want := range []string{"retry-after=11", "x-ratelimit-remaining-tokens=0", "x-ratelimit-limit-tokens=100000", "apim-request-id=abc-123"} {
		if !strings.Contains(b.limits, want) {
			t.Errorf("faltou %q em %q", want, b.limits)
		}
	}
	if strings.Contains(b.limits, "segredo") || strings.Contains(b.limits, "irrelevante") || strings.Contains(strings.ToLower(b.limits), "set-cookie") {
		t.Errorf("só cabeçalhos de limite e de identificação: %q", b.limits)
	}
}

func TestRepeatedInvalidCredentialsFromOneOriginAreBlockedWithoutRevealingAnything(t *testing.T) {
	e := newEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	good := e.token
	e.token = "AVT-inventada"
	var last int
	for i := 0; i < maxAuthFailures; i++ {
		last = e.post("/v1/chat/completions", `{}`).StatusCode
		if last != 401 {
			t.Fatalf("a credencial inválida sempre responde 401 igual, veio %d na tentativa %d", last, i)
		}
	}
	// passou do limite: a origem é bloqueada, mesmo com a credencial certa, até a janela acabar
	if code := e.post("/v1/chat/completions", `{}`).StatusCode; code != http.StatusTooManyRequests {
		t.Fatalf("depois do limite = %d", code)
	}
	e.token = good
	if code := e.post("/v1/chat/completions", `{}`).StatusCode; code != http.StatusTooManyRequests {
		t.Fatalf("a origem segue bloqueada = %d", code)
	}
}
