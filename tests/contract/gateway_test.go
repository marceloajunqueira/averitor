package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/gateway"
)

var gwKey = bytes.Repeat([]byte{9}, 32)

// gwEnv monta um gateway (sem TLS) na frente de um app de teste que devolve os cabeçalhos que recebeu.
type gwEnv struct {
	t     *testing.T
	srv   *gateway.Server
	store *gateway.Store
	keys  *gateway.Keys
	app   *httptest.Server
	now   time.Time
	mu    sync.Mutex
}

const (
	hostProt = "orcamento.apps.acme.com"
	hostPub  = "site.apps.acme.com"
)

func newGW(t *testing.T, dataDir string) *gwEnv {
	t.Helper()
	e := &gwEnv{t: t, now: time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)}
	e.app = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"host": r.Host, "headers": r.Header, "path": r.URL.RequestURI()})
	}))
	t.Cleanup(e.app.Close)
	var err error
	if e.keys, err = gateway.NewKeys(gwKey); err != nil {
		t.Fatal(err)
	}
	e.store = gateway.NewStore(dataDir)
	e.srv = &gateway.Server{Store: e.store, Keys: e.keys, ConsoleURL: "https://averitor.acme.com", Secure: false, Now: func() time.Time {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.now
	}}
	return e
}

func (e *gwEnv) advance(d time.Duration) { e.mu.Lock(); e.now = e.now.Add(d); e.mu.Unlock() }

func (e *gwEnv) snapshot(emails ...string) {
	e.t.Helper()
	err := e.store.Set(&gateway.Snapshot{Version: 1, SessionHours: 8, RevocationMinutes: 5, Routes: map[string]gateway.Route{
		hostProt: {AppID: "a1", Visibility: gateway.VisibilityProtected, Upstream: e.app.URL, Emails: emails},
		hostPub:  {AppID: "a2", Visibility: gateway.VisibilityPublic, Upstream: e.app.URL},
	}})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *gwEnv) do(host, path string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "http://"+host+path, nil)
	req.RemoteAddr = "203.0.113.9:4444"
	if mutate != nil {
		mutate(req)
	}
	rr := httptest.NewRecorder()
	e.srv.ServeHTTP(rr, req)
	return rr
}

func (e *gwEnv) ticket(host, email string, at time.Time) string {
	jti, _ := gateway.NewJTI()
	tk, err := e.keys.IssueTicket(host, email, "Ana", jti, at)
	if err != nil {
		e.t.Fatal(err)
	}
	return tk
}

// login faz o /_averitor/callback com um ticket válido e devolve o cookie emitido.
func (e *gwEnv) login(host, email string) *http.Cookie {
	e.t.Helper()
	rr := e.do(host, "/_averitor/callback?ticket="+url.QueryEscape(e.ticket(host, email, e.srvNow()))+"&rd=%2Fpainel%3Fa%3D1", nil)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/painel?a=1" {
		e.t.Fatalf("callback = %d %s loc=%q", rr.Code, rr.Body, rr.Header().Get("Location"))
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == gateway.CookieName(false) {
			return c
		}
	}
	e.t.Fatal("o callback deve emitir o cookie")
	return nil
}

func (e *gwEnv) srvNow() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }

type echo struct {
	Host    string              `json:"host"`
	Headers map[string][]string `json:"headers"`
	Path    string              `json:"path"`
}

func decodeEcho(t *testing.T, rr *httptest.ResponseRecorder) echo {
	t.Helper()
	var v echo
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &v) != nil {
		t.Fatalf("resposta do app = %d %s", rr.Code, rr.Body)
	}
	return v
}

func TestGatewayDropsIdentityHeadersAndInjectsOnlyVerifiedOnes(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	forge := func(r *http.Request) {
		r.Header.Set("X-Averitor-User-Email", "chefe@acme.com")
		r.Header.Set("X-Averitor-User-Name", "Chefe")
		r.Header.Set("X-Forwarded-User", "chefe")
		r.Header.Set("X-Averitor-Gateway", "0")
	}
	// app público: nenhum cabeçalho de identidade, nem os falsos
	got := decodeEcho(t, e.do(hostPub, "/oi", forge))
	for _, h := range []string{"X-Averitor-User-Email", "X-Averitor-User-Name", "X-Forwarded-User", "X-Averitor-Gateway"} {
		if v := got.Headers[h]; len(v) > 0 {
			t.Fatalf("app público recebeu %s=%v", h, v)
		}
	}
	if got.Host != hostPub || got.Path != "/oi" {
		t.Fatalf("o app deve ver o host original: %+v", got)
	}
	// app protegido: só a identidade verificada, vinda do cookie
	c := e.login(hostProt, "ana@acme.com")
	got = decodeEcho(t, e.do(hostProt, "/", func(r *http.Request) {
		forge(r)
		r.AddCookie(c)
		r.AddCookie(&http.Cookie{Name: "tema", Value: "escuro"})
	}))
	if strings.Join(got.Headers["Cookie"], ";") != "tema=escuro" {
		t.Fatalf("os demais cookies seguem ao app: %v", got.Headers["Cookie"])
	}
	if got.Headers["X-Averitor-User-Email"][0] != "ana@acme.com" || got.Headers["X-Averitor-User-Name"][0] != "Ana" || got.Headers["X-Averitor-Gateway"][0] != "1" {
		t.Fatalf("identidade injetada = %+v", got.Headers)
	}
	if got.Headers["Cookie"] != nil && strings.Contains(strings.Join(got.Headers["Cookie"], ";"), gateway.CookieName(false)) {
		t.Fatalf("o cookie do gateway não vai ao app: %v", got.Headers["Cookie"])
	}
	if len(got.Headers["X-Averitor-User-Email"]) != 1 || len(got.Headers["X-Forwarded-User"]) != 0 {
		t.Fatalf("o valor falso deve sumir: %+v", got.Headers)
	}
	if !strings.Contains(strings.Join(got.Headers["X-Forwarded-For"], ","), "203.0.113.9") || got.Headers["X-Forwarded-Host"][0] != hostProt {
		t.Fatalf("encaminhamento = %+v", got.Headers)
	}
}

func TestGatewayAsksLoginWithRedirectOrJSON(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	rr := e.do(hostProt, "/relatorio?mes=10", nil)
	loc, _ := url.Parse(rr.Header().Get("Location"))
	if rr.Code != http.StatusFound || loc.Host != "averitor.acme.com" || loc.Path != "/apps-auth/start" || loc.Query().Get("host") != hostProt || loc.Query().Get("rd") != "/relatorio?mes=10" {
		t.Fatalf("redirect = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	st, err := e.keys.VerifyState(loc.Query().Get("st"), e.srvNow())
	if err != nil || st.Host != hostProt || st.RD != "/relatorio?mes=10" {
		t.Fatalf("estado = %+v %v", st, err)
	}
	// POST ou pedido de JSON recebem 401 com o endereço, sem perder o corpo no redirecionamento
	rr = e.do(hostProt, "/api", func(r *http.Request) { r.Method = "POST" })
	if rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), `"loginUrl"`) {
		t.Fatalf("POST = %d %s", rr.Code, rr.Body)
	}
	rr = e.do(hostProt, "/api", func(r *http.Request) { r.Header.Set("Accept", "application/json") })
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("JSON = %d", rr.Code)
	}
	// a página de acesso negado não vaza para quem nem logou; host desconhecido é 404
	if rr := e.do("outro.apps.acme.com", "/", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("host desconhecido = %d", rr.Code)
	}
}

func TestGatewayRejectsBadTickets(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	cb := func(host, ticket string) int {
		return e.do(host, "/_averitor/callback?ticket="+url.QueryEscape(ticket)+"&rd=/", nil).Code
	}
	good := e.ticket(hostProt, "ana@acme.com", e.srvNow())
	if got := cb(hostProt, good); got != http.StatusFound {
		t.Fatalf("válido = %d", got)
	}
	if got := cb(hostProt, good); got != http.StatusBadRequest {
		t.Fatalf("reutilizado = %d", got)
	}
	if got := cb(hostProt, e.ticket(hostPub, "ana@acme.com", e.srvNow())); got != http.StatusBadRequest {
		t.Fatalf("de outro host = %d", got)
	}
	if got := cb(hostProt, e.ticket(hostProt, "ana@acme.com", e.srvNow().Add(-2*time.Minute))); got != http.StatusBadRequest {
		t.Fatalf("expirado = %d", got)
	}
	tampered := e.ticket(hostProt, "ana@acme.com", e.srvNow())
	tampered = tampered[:len(tampered)-3] + "AAA"
	if got := cb(hostProt, tampered); got != http.StatusBadRequest {
		t.Fatalf("adulterado = %d", got)
	}
	if got := cb(hostProt, "nao-e-ticket"); got != http.StatusBadRequest {
		t.Fatalf("lixo = %d", got)
	}
	// assinado com outra chave
	other, _ := gateway.NewKeys(bytes.Repeat([]byte{1}, 32))
	jti, _ := gateway.NewJTI()
	forged, _ := other.IssueTicket(hostProt, "ana@acme.com", "Ana", jti, e.srvNow())
	if got := cb(hostProt, forged); got != http.StatusBadRequest {
		t.Fatalf("outra chave = %d", got)
	}
	// ticket válido de quem não está na lista: acesso negado, sem cookie
	rr := e.do(hostProt, "/_averitor/callback?ticket="+url.QueryEscape(e.ticket(hostProt, "intruso@acme.com", e.srvNow())), nil)
	if rr.Code != http.StatusForbidden || len(rr.Result().Cookies()) != 0 {
		t.Fatalf("fora da lista = %d cookies=%v", rr.Code, rr.Result().Cookies())
	}
}

func TestGatewayRefusesOpenRedirects(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	for rd, want := range map[string]string{
		"https://evil.example/x": "/", "//evil.example/x": "/", "/\\evil.example": "/", "javascript:alert(1)": "/", "": "/", "/ok?x=1": "/ok?x=1",
	} {
		rr := e.do(hostProt, "/_averitor/callback?ticket="+url.QueryEscape(e.ticket(hostProt, "ana@acme.com", e.srvNow()))+"&rd="+url.QueryEscape(rd), nil)
		if rr.Code != http.StatusFound || rr.Header().Get("Location") != want {
			t.Fatalf("rd=%q -> %d %q (esperado %q)", rd, rr.Code, rr.Header().Get("Location"), want)
		}
	}
	for rd, want := range map[string]string{"//evil.com": "/", "https://evil.com": "/", "/a/b": "/a/b"} {
		if got := gateway.SafeRD(rd); got != want {
			t.Fatalf("SafeRD(%q) = %q", rd, got)
		}
	}
}

func TestGatewayCookieDoesNotWorkOnAnotherHostAndExpires(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	e.store.Set(&gateway.Snapshot{Version: 2, SessionHours: 8, Routes: map[string]gateway.Route{
		hostProt:          {AppID: "a1", Visibility: gateway.VisibilityProtected, Upstream: e.app.URL, Emails: []string{"ana@acme.com"}},
		"b.apps.acme.com": {AppID: "a3", Visibility: gateway.VisibilityProtected, Upstream: e.app.URL, Emails: []string{"ana@acme.com"}},
	}})
	c := e.login(hostProt, "ana@acme.com")
	if rr := e.do("b.apps.acme.com", "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != http.StatusFound {
		t.Fatalf("cookie de outro host = %d", rr.Code)
	}
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != 200 {
		t.Fatalf("no próprio host = %d", rr.Code)
	}
	e.advance(9 * time.Hour)
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != http.StatusFound {
		t.Fatalf("cookie expirado = %d", rr.Code)
	}
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value + "x"}) }); rr.Code != http.StatusFound {
		t.Fatalf("cookie adulterado = %d", rr.Code)
	}
}

func TestGatewayRevocationAppliesOnTheNextRequestEvenWithAValidCookie(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com", "bruno@acme.com")
	c := e.login(hostProt, "ana@acme.com")
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != 200 {
		t.Fatalf("antes = %d", rr.Code)
	}
	e.snapshot("bruno@acme.com") // a Ana saiu da lista
	rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) })
	if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "Acesso negado") {
		t.Fatalf("depois = %d %s", rr.Code, rr.Body)
	}
	// o app deixou de ser gerido: some das rotas e o gateway responde 404
	e.store.Set(&gateway.Snapshot{Version: 3, Routes: map[string]gateway.Route{}})
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != http.StatusNotFound {
		t.Fatalf("sem rota = %d", rr.Code)
	}
}

func TestGatewayKeepsServingWithTheControlPlaneDownAndRestoresTheSnapshotFile(t *testing.T) {
	dir := t.TempDir()
	e := newGW(t, dir)
	if rr := e.do(hostProt, "/", nil); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("sem snapshot nenhum = %d", rr.Code)
	}
	var down bool
	var mu sync.Mutex
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer tok-1234567890abcdef" {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		if down {
			http.Error(w, "", http.StatusBadGateway)
			return
		}
		snap := gateway.Snapshot{Version: 7, SessionHours: 8, Routes: map[string]gateway.Route{
			hostProt: {AppID: "a1", Visibility: gateway.VisibilityProtected, Upstream: e.app.URL, Emails: []string{"ana@acme.com"}}}}
		w.Header().Set("ETag", gateway.ETagOf(&snap))
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer control.Close()
	client := &gateway.Client{ControlURL: control.URL, Token: "tok-1234567890abcdef"}
	snap, err := client.Fetch(context.Background(), "", 0)
	if err != nil || snap == nil || snap.Version != 7 {
		t.Fatalf("fetch = %+v %v", snap, err)
	}
	if err := e.store.Set(snap); err != nil {
		t.Fatal(err)
	}
	c := e.login(hostProt, "ana@acme.com")

	mu.Lock()
	down = true
	mu.Unlock()
	if _, err := client.Fetch(context.Background(), e.store.ETag(), 0); err == nil {
		t.Fatal("com o Averitor fora do ar, a busca falha")
	}
	// quem já tem cookie continua acessando; sem cookie, o login não é possível (o redirecionamento aponta ao Averitor parado)
	if rr := e.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != 200 {
		t.Fatalf("com cookie e Averitor parado = %d", rr.Code)
	}
	// reinício do gateway: o snapshot volta do arquivo
	if !gateway.NewStore(dir).Ready() {
		t.Fatal("o snapshot deve voltar do arquivo")
	}
	e3 := newGW(t, dir)
	e3.srv.Keys = e.keys
	if rr := e3.do(hostProt, "/", func(r *http.Request) { r.AddCookie(c) }); rr.Code != 200 {
		t.Fatalf("depois do reinício = %d", rr.Code)
	}
}

func TestGatewayLogoutAndHealth(t *testing.T) {
	e := newGW(t, "")
	e.snapshot("ana@acme.com")
	rr := e.do(hostProt, "/_averitor/logout", nil)
	cs := rr.Result().Cookies()
	if rr.Code != http.StatusNoContent || len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Fatalf("logout = %d %v", rr.Code, cs)
	}
	if rr := e.do(hostProt, "/_averitor/health", nil); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"version":1`) {
		t.Fatalf("health = %d %s", rr.Code, rr.Body)
	}
	if rr := e.do(hostProt, "/_averitor/outra", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("rota reservada desconhecida = %d", rr.Code)
	}
}
